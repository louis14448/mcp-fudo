package fudo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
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

// RateLimitError is an HTTP 429 from FUDO. After is the Retry-After delay,
// 0 when FUDO sent none. It matches errors.Is(err, ErrRateLimit).
type RateLimitError struct{ After time.Duration }

func (e *RateLimitError) Error() string        { return ErrRateLimit.Error() }
func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimit }

type FudoClient interface {
	Get(ctx context.Context, path string, params url.Values) ([]byte, error)
	Post(ctx context.Context, path string, body any) ([]byte, error)
}

// Retry defaults, used when New gets no WithRetry option or a value <= 0.
const (
	DefaultMaxRetries  = 3
	DefaultRetryBudget = 10 * time.Minute // FUDO asks ~270 s after ~100 requests per 5 min
)

// rateLimitBackoff lists the waits before each retry after HTTP 429. Retries
// past the end of the list reuse its last value.
var rateLimitBackoff = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

// FUDO logs in on a host of its own. The former address on the API host,
// /authenticate, answers 401 to valid credentials since December 2026.
const (
	apiURL   = "https://api.fu.do"
	loginURL = "https://auth.fu.do/api"
)

// loginURLFor returns the login address that goes with an API address. Any
// other server than FUDO, such as a test server, logs in on /authenticate.
func loginURLFor(baseURL string) string {
	if strings.TrimRight(baseURL, "/") == apiURL {
		return loginURL
	}
	return baseURL + "/authenticate"
}

type Client struct {
	baseURL    string
	loginURL   string
	login      string
	password   string
	httpClient *http.Client

	maxRetries  int
	retryBudget time.Duration
	sleep       func(ctx context.Context, d time.Duration) error
	jitter      func(d time.Duration) time.Duration

	mu       sync.Mutex // guards token and inflight
	token    string
	inflight *authCall // the login in progress, shared by every waiter
}

// authCall is one login shared by concurrent callers.
type authCall struct {
	done chan struct{}
	err  error
}

// authTimeout bounds one login, which runs detached from any caller.
const authTimeout = 30 * time.Second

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

// New returns a FUDO client. A timeout <= 0 uses 30 s, so no request can
// hang forever.
func New(baseURL, login, password string, timeout time.Duration, opts ...Option) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	c := &Client{
		baseURL:     baseURL,
		loginURL:    loginURLFor(baseURL),
		login:       login,
		password:    password,
		httpClient:  &http.Client{Timeout: timeout},
		maxRetries:  DefaultMaxRetries,
		retryBudget: DefaultRetryBudget,
		sleep:       sleepCtx,
		jitter:      addJitter,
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

// authenticate logs in and returns a new token.
func (c *Client) authenticate(ctx context.Context) (string, error) {
	body, _ := json.Marshal(map[string]string{"login": c.login, "password": c.password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.loginURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("fudo-cluster-id", "0")
	req.Header.Set("Origin", "https://app-v2.fu.do")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:151.0) Gecko/20100101 Firefox/151.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	// A redirect could send the password to another host: never follow one.
	login := *c.httpClient
	login.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := login.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", &RateLimitError{After: retryAfter(resp.Header.Get("Retry-After"))} // retried by doWithRetry
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fudo: authenticate returned %d", resp.StatusCode)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if result.Token == "" {
		return "", errors.New("fudo: authenticate returned no token")
	}
	return result.Token, nil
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
		data, err := c.do(ctx, method, path, params, body, "", true)
		if !errors.Is(err, ErrRateLimit) || attempt >= c.maxRetries {
			return data, err
		}
		wait := rateLimitBackoff[min(attempt, len(rateLimitBackoff)-1)]
		var rl *RateLimitError
		if errors.As(err, &rl) && rl.After > wait {
			wait = rl.After
		}
		wait = c.jitter(wait)
		if waited+wait > c.retryBudget {
			return nil, fmt.Errorf("%w: next wait %s would pass the retry budget %s after %d attempts", ErrRateLimit, wait.Round(time.Second), c.retryBudget, attempt+1)
		}
		if err := c.sleep(ctx, wait); err != nil {
			return nil, err
		}
		waited += wait
	}
}

// currentToken returns the cached token, logging in first when there is
// none or when it is still the rejected token stale. Concurrent callers
// share one login; each waiter can still give up when its ctx ends.
func (c *Client) currentToken(ctx context.Context, stale string) (string, error) {
	c.mu.Lock()
	if c.token != "" && c.token != stale {
		token := c.token
		c.mu.Unlock()
		return token, nil
	}
	call := c.inflight
	if call == nil {
		call = &authCall{done: make(chan struct{})}
		c.inflight = call
		go c.runAuth(ctx, call)
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-call.done:
	}
	if call.err != nil {
		return "", call.err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token, nil
}

// runAuth performs the shared login. It is detached from the caller's
// cancellation, so one caller giving up does not fail the others, and
// bounded by authTimeout.
func (c *Client) runAuth(ctx context.Context, call *authCall) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), authTimeout)
	defer cancel()
	token, err := c.authenticate(ctx)
	c.mu.Lock()
	if err == nil {
		c.token = token
	}
	call.err = err
	c.inflight = nil
	c.mu.Unlock()
	close(call.done)
}

// do sends one request with the cached token, unless that token is stale
// (rejected before). On 401 it re-authenticates once and retries. It returns
// a *RateLimitError on 429, with the Retry-After delay when FUDO sends one.
func (c *Client) do(ctx context.Context, method, path string, params url.Values, body any, stale string, retryAuth bool) ([]byte, error) {
	token, err := c.currentToken(ctx, stale)
	if err != nil {
		return nil, err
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
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, u, bodyReader)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if retryAuth {
			// Drop only the rejected token: a concurrent caller may already
			// hold a fresh one, which currentToken then reuses.
			return c.do(ctx, method, path, params, body, token, false)
		}
		return nil, ErrUnauthorized
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusTooManyRequests:
		return nil, &RateLimitError{After: retryAfter(resp.Header.Get("Retry-After"))}
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("fudo: HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	return data, err
}

// addJitter adds up to 10% to d, so concurrent callers that hit the rate
// limit together do not all retry at the same instant.
func addJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return d + rand.N(d/10+1)
}

// retryAfter parses a Retry-After header given in seconds; other forms give 0.
func retryAfter(h string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || secs <= 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}
