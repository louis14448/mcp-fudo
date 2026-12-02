package fudo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrUnauthorized = errors.New("fudo: unauthorized")
	ErrNotFound     = errors.New("fudo: not found")
	ErrRateLimit    = errors.New("fudo: rate limit")
)

type FudoClient interface {
	Get(ctx context.Context, path string, params url.Values) ([]byte, error)
	Post(ctx context.Context, path string, body any) ([]byte, error)
}

// Retry defaults, used when New gets no WithRetry option or a value <= 0.
const (
	DefaultMaxRetries  = 3
	DefaultRetryBudget = 2 * time.Minute
)

// rateLimitBackoff lists the waits before each retry after HTTP 429. Retries
// past the end of the list reuse its last value.
var rateLimitBackoff = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

type Client struct {
	baseURL    string
	login      string
	password   string
	httpClient *http.Client

	maxRetries  int
	retryBudget time.Duration
	sleep       func(ctx context.Context, d time.Duration) error

	mu    sync.Mutex // guards token
	token string

	authMu sync.Mutex // single-flights authentication
}

// Option configures a Client.
type Option func(*Client)

// WithRetry sets how many times a request is retried after HTTP 429 and the
// total time one call may spend waiting between those retries. A value <= 0
// keeps the default (DefaultMaxRetries, DefaultRetryBudget).
func WithRetry(maxRetries int, budget time.Duration) Option {
	return func(c *Client) {
		if maxRetries > 0 {
			c.maxRetries = maxRetries
		}
		if budget > 0 {
			c.retryBudget = budget
		}
	}
}

func New(baseURL, login, password string, timeout time.Duration, opts ...Option) *Client {
	c := &Client{
		baseURL:     baseURL,
		login:       login,
		password:    password,
		httpClient:  &http.Client{Timeout: timeout},
		maxRetries:  DefaultMaxRetries,
		retryBudget: DefaultRetryBudget,
		sleep:       sleepCtx,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// sleepCtx waits for d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) authenticate(ctx context.Context) error {
	body, _ := json.Marshal(map[string]string{"login": c.login, "password": c.password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/authenticate", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("fudo-cluster-id", "0")
	req.Header.Set("Origin", "https://app-v2.fu.do")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:151.0) Gecko/20100101 Firefox/151.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fudo: authenticate returned %d", resp.StatusCode)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	c.mu.Lock()
	c.token = result.Token
	c.mu.Unlock()
	return nil
}

func (c *Client) Get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	return c.doWithRetry(ctx, http.MethodGet, path, params, nil)
}

func (c *Client) Post(ctx context.Context, path string, body any) ([]byte, error) {
	return c.doWithRetry(ctx, http.MethodPost, path, nil, body)
}

// doWithRetry runs one request and retries it after HTTP 429, at most
// maxRetries times and within retryBudget of total waiting. A Retry-After
// header (in seconds) overrides the backoff step when it is longer.
func (c *Client) doWithRetry(ctx context.Context, method, path string, params url.Values, body any) ([]byte, error) {
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		data, hint, err := c.do(ctx, method, path, params, body, "", true)
		if !errors.Is(err, ErrRateLimit) || attempt >= c.maxRetries {
			return data, err
		}
		wait := rateLimitBackoff[min(attempt, len(rateLimitBackoff)-1)]
		if hint > wait {
			wait = hint
		}
		if waited+wait > c.retryBudget {
			return nil, fmt.Errorf("%w: retry budget %s exhausted after %d attempts", ErrRateLimit, c.retryBudget, attempt+1)
		}
		if err := c.sleep(ctx, wait); err != nil {
			return nil, err
		}
		waited += wait
	}
}

// currentToken returns the cached token, authenticating first when there is
// none or when it is still the rejected token stale. Concurrent callers share
// one authentication.
func (c *Client) currentToken(ctx context.Context, stale string) (string, error) {
	c.mu.Lock()
	token := c.token
	c.mu.Unlock()
	if token != "" && token != stale {
		return token, nil
	}

	c.authMu.Lock()
	defer c.authMu.Unlock()
	c.mu.Lock()
	token = c.token
	c.mu.Unlock()
	if token != "" && token != stale {
		return token, nil // another caller authenticated while we waited
	}
	if err := c.authenticate(ctx); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token, nil
}

// do sends one request with the cached token, unless that token is stale
// (rejected before). On 401 it re-authenticates once and retries. It returns
// ErrRateLimit on 429, with the Retry-After delay when FUDO sends one.
func (c *Client) do(ctx context.Context, method, path string, params url.Values, body any, stale string, retryAuth bool) ([]byte, time.Duration, error) {
	token, err := c.currentToken(ctx, stale)
	if err != nil {
		return nil, 0, err
	}

	u := c.baseURL + path
	if len(params) > 0 {
		// FUDO rejects %3A in timestamps — use literal colons in the query string
		u += "?" + strings.ReplaceAll(params.Encode(), "%3A", ":")
	}

	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("fudo-cluster-id", "0")
	req.Header.Set("Origin", "https://app-v2.fu.do")
	req.Header.Set("Referer", "https://app-v2.fu.do/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:151.0) Gecko/20100101 Firefox/151.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if retryAuth {
			// Drop only the rejected token: a concurrent caller may already
			// hold a fresh one, which currentToken then reuses.
			return c.do(ctx, method, path, params, body, token, false)
		}
		return nil, 0, ErrUnauthorized
	case http.StatusNotFound:
		return nil, 0, ErrNotFound
	case http.StatusTooManyRequests:
		return nil, retryAfter(resp.Header.Get("Retry-After")), ErrRateLimit
	}
	if resp.StatusCode >= 400 {
		return nil, 0, fmt.Errorf("fudo: HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	return data, 0, err
}

// retryAfter parses a Retry-After header given in seconds; other forms give 0.
func retryAfter(h string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || secs <= 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}
