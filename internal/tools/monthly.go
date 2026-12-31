package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// maxMonths is the most months of one grouped call. Each month is one FUDO
// request, plus one for the total, and FUDO allows about 100 requests per
// 5 minutes per account.
const maxMonths = 24

// monthConcurrency is how many months are requested at the same time.
var monthConcurrency = 3

// maxMonthFailures is how many failed requests stop a grouped call. It bounds
// the login attempts when FUDO refuses the login, and the time lost when FUDO
// is down.
const maxMonthFailures = 3

// Notes of a month that is not a whole, finished month.
const (
	noteCut        = "partial month: only the days from t1 to t2"
	noteInProgress = "month in progress"
	noteFuture     = "period in the future"
)

// groupByMonthParam is the parameter of the tools that summary serves.
var groupByMonthParam = Param{Name: "group_by", Description: "month = un résumé par mois civil (months) et le total de la période (total), en un seul appel, 24 mois max. " +
	"Chaque mois donne la même réponse (data) qu'un appel séparé. Absent : un seul résumé pour toute la période"}

// summaryFetch reads one FUDO summary for the days t1 to t2, both included.
type summaryFetch func(ctx context.Context, t1, t2 string) ([]byte, error)

// summary answers a summary tool: one FUDO answer as it is, or one per
// calendar month with group_by=month.
func summary(ctx context.Context, params map[string]any, fetch summaryFetch) (string, error) {
	t1, t2 := stringParam(params, "t1"), stringParam(params, "t2")
	if v := params["group_by"]; v != nil {
		if _, ok := v.(string); !ok {
			return "", errors.New("invalid group_by: expected the text month")
		}
	}
	switch g := stringParam(params, "group_by"); g {
	case "":
		data, err := fetch(ctx, t1, t2)
		if err != nil {
			return "", err
		}
		return string(data), nil
	case "month":
		return summaryByMonth(ctx, t1, t2, fetch)
	default:
		return "", fmt.Errorf("invalid group_by %q: the only value is month", g)
	}
}

// monthSpan is the part of one calendar month inside the asked period.
type monthSpan struct{ Month, T1, T2, Note string }

// monthSpans cuts the days from to to (both included) at the month limits.
// The spans follow each other without a gap or a shared day.
func monthSpans(from, to, today time.Time) []monthSpan {
	var spans []monthSpan
	for start := from; !start.After(to); {
		first := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
		next := first.AddDate(0, 1, 0)
		last := next.AddDate(0, 0, -1)
		end := last
		if to.Before(end) {
			end = to
		}
		s := monthSpan{Month: start.Format("2006-01"), T1: start.Format(time.DateOnly), T2: end.Format(time.DateOnly)}
		if start.After(first) || end.Before(last) {
			s.Note = noteCut
		}
		var when string
		if start.After(today) {
			when = noteFuture
		} else if !end.Before(today) {
			when = noteInProgress
		}
		if s.Note != "" && when != "" {
			s.Note += "; "
		}
		s.Note += when
		spans = append(spans, s)
		start = next
	}
	return spans
}

// periodSpans cuts the days t1 to t2 (both included) at the month limits. More
// than limit months is an error.
func periodSpans(t1, t2 string, limit int) ([]monthSpan, error) {
	if _, _, err := dayRange(t1, t2); err != nil {
		return nil, err
	}
	from, _ := parseDate(t1)
	to, _ := parseDate(t2)
	if n := (to.Year()-from.Year())*12 + int(to.Month()-from.Month()) + 1; n > limit {
		return nil, fmt.Errorf("%d months from %s to %s, at most %d in one call: split the period", n, t1, t2, limit)
	}
	y, m, d := nowFunc().In(santiagoLocation()).Date()
	return monthSpans(from, to, time.Date(y, m, d, 0, 0, 0, 0, time.UTC)), nil
}

// monthEntry is one month of the answer. It holds data or error, never both.
type monthEntry struct {
	Month string          `json:"month"`
	T1    string          `json:"t1"`
	T2    string          `json:"t2"`
	Note  string          `json:"note,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

type monthlyAnswer struct {
	Months []monthEntry `json:"months"`
	// MissingMonths names the months without data, so that none is taken for zero.
	MissingMonths []string        `json:"missing_months,omitempty"`
	Total         json.RawMessage `json:"total,omitempty"`
	TotalError    string          `json:"total_error,omitempty"`
}

func summaryByMonth(ctx context.Context, t1, t2 string, fetch summaryFetch) (string, error) {
	spans, err := periodSpans(t1, t2, maxMonths)
	if err != nil {
		return "", err
	}

	// The total is a figure of FUDO too: the last request asks for the whole
	// period. One month is its own total.
	requests := spans
	if len(spans) > 1 {
		requests = append(spans[:len(spans):len(spans)], monthSpan{T1: t1, T2: t2})
	}
	data, errs, stop := fetchSpans(ctx, requests, fetch)
	if ctx.Err() != nil && errors.Join(errs...) != nil {
		return "", ctx.Err()
	}

	answer := monthlyAnswer{Months: make([]monthEntry, len(spans))}
	for i, s := range spans {
		answer.Months[i] = monthEntry{Month: s.Month, T1: s.T1, T2: s.T2, Note: s.Note, Data: data[i]}
		if errs[i] != nil {
			answer.Months[i].Error = errs[i].Error()
			answer.MissingMonths = append(answer.MissingMonths, s.Month)
		}
	}
	if len(answer.MissingMonths) == len(spans) {
		if stop == nil {
			stop = errs[0]
		}
		return "", fmt.Errorf("no month could be read: %w", stop)
	}
	last := len(requests) - 1
	answer.Total = data[last]
	if errs[last] != nil {
		answer.TotalError = errs[last].Error()
	}
	out, err := json.Marshal(answer)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// fetchSpans runs one fetch per span, monthConcurrency at a time. data[i] or
// errs[i] is set for every span i. No new fetch starts after a rate limit,
// which the client has already waited for, a refused token or maxMonthFailures
// failures: stop is then the error that ended the work.
func fetchSpans(ctx context.Context, spans []monthSpan, fetch summaryFetch) (data []json.RawMessage, errs []error, stop error) {
	data, errs = make([]json.RawMessage, len(spans)), make([]error, len(spans))
	var (
		mu       sync.Mutex // guards next, failures and stop
		next     int
		failures int
		wg       sync.WaitGroup
	)
	for range min(monthConcurrency, len(spans)) {
		wg.Go(func() {
			for {
				mu.Lock()
				i, stopped := next, stop
				next++
				mu.Unlock()
				if i >= len(spans) {
					return
				}
				if err := ctx.Err(); err != nil {
					errs[i] = err
					continue
				}
				if stopped != nil {
					errs[i] = fmt.Errorf("not requested, an earlier request failed: %w", stopped)
					continue
				}
				data[i], errs[i] = fetchSpan(ctx, spans[i], fetch)
				if err := errs[i]; err != nil {
					final := errors.Is(err, fudo.ErrRateLimit) || errors.Is(err, fudo.ErrUnauthorized)
					mu.Lock()
					failures++
					if stop == nil && (final || failures >= maxMonthFailures) {
						stop = err
					}
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	return data, errs, stop
}

// fetchSpan runs one fetch. An answer without a summary is an error, so that it
// is not taken for a month without sales.
func fetchSpan(ctx context.Context, s monthSpan, fetch summaryFetch) (json.RawMessage, error) {
	raw, err := fetch(ctx, s.T1, s.T2)
	if err != nil {
		return nil, err
	}
	if !hasSummary(raw) {
		return nil, errors.New("FUDO gave an answer without a summary")
	}
	return bytes.TrimSpace(raw), nil
}

// hasSummary tells whether raw holds the main figure of a summary: totals for
// the sales, data.attributes.total for the expenses. It can be empty or zero.
func hasSummary(raw []byte) bool {
	var doc struct {
		Totals []json.RawMessage `json:"totals"`
		Data   struct {
			Attributes map[string]json.RawMessage `json:"attributes"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	_, expenses := doc.Data.Attributes["total"]
	return doc.Totals != nil || expenses
}
