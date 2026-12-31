package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/fudo"
)

// emptySummary passes for the answer of both routes, without sales or expenses.
const emptySummary = `{"totals":[],"data":{"attributes":{"total":0}}}`

// summaryFrom is an answer that tells which period it is for.
func summaryFrom(day string) string {
	return `{"from":"` + day + `","totals":[],"data":{"attributes":{"total":0}}}`
}

// period is the range of one FUDO request, as sent.
type period struct{ from, to string }

// monthlyFake answers both summary routes and records the period of every
// request. answer gets the first Santiago day of the period (YYYY-MM-DD).
type monthlyFake struct {
	mu      sync.Mutex
	periods []period
	answer  func(day string) ([]byte, error)
}

func (f *monthlyFake) reply(day string, p period) ([]byte, error) {
	f.mu.Lock()
	f.periods = append(f.periods, p)
	f.mu.Unlock()
	if f.answer != nil {
		return f.answer(day)
	}
	return []byte(summaryFrom(day)), nil
}

func (f *monthlyFake) client() *mockClient {
	return &mockClient{
		getFunc: func(_ context.Context, path string, q url.Values) ([]byte, error) {
			if path != "/sales_summary" {
				return nil, fmt.Errorf("unexpected GET %s", path)
			}
			from, err := time.Parse(fudoTimeLayout, q.Get("t1"))
			if err != nil {
				return nil, err
			}
			return f.reply(from.In(santiagoLocation()).Format(time.DateOnly), period{q.Get("t1"), q.Get("t2")})
		},
		postFunc: func(_ context.Context, path string, body any) ([]byte, error) {
			if path != "/v1alpha1/expenses/summaries" {
				return nil, fmt.Errorf("unexpected POST %s", path)
			}
			raw, _ := json.Marshal(body)
			var doc struct {
				Data struct {
					Attributes struct {
						Filter struct{ Date, Canceled string }
					}
				}
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				return nil, err
			}
			filter := doc.Data.Attributes.Filter
			if filter.Canceled != "neq.true" {
				return nil, fmt.Errorf("canceled = %q", filter.Canceled)
			}
			from, to, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(filter.Date, "and(gte."), ")"), ",lte.")
			if !ok {
				return nil, fmt.Errorf("date = %q", filter.Date)
			}
			return f.reply(from, period{from, to})
		},
	}
}

var monthlyTools = []string{"get_sales_summary", "get_expenses_summary"}

func callMonthly(t *testing.T, client fudo.FudoClient, tool, t1, t2 string) monthlyAnswer {
	t.Helper()
	out, err := toolNamed(t, All(client), tool).Handler(context.Background(), map[string]any{"t1": t1, "t2": t2, "group_by": "month"})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	var a monthlyAnswer
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("%s: %v in %s", tool, err, out)
	}
	return a
}

func spansOf(a monthlyAnswer) []string {
	var got []string
	for _, m := range a.Months {
		got = append(got, m.Month+" "+m.T1+" "+m.T2)
	}
	return got
}

func TestByMonth_yearHasTwelveMonthsAndThirteenRequests(t *testing.T) {
	withNow(t, time.Date(2027, 3, 1, 15, 0, 0, 0, time.UTC))
	want := []string{
		"2026-01 2026-01-01 2026-01-31", "2026-02 2026-02-01 2026-02-28", "2026-03 2026-03-01 2026-03-31",
		"2026-04 2026-04-01 2026-04-30", "2026-05 2026-05-01 2026-05-31", "2026-06 2026-06-01 2026-06-30",
		"2026-07 2026-07-01 2026-07-31", "2026-08 2026-08-01 2026-08-31", "2026-09 2026-09-01 2026-09-30",
		"2026-10 2026-10-01 2026-10-31", "2026-11 2026-11-01 2026-11-30", "2026-12 2026-12-01 2026-12-31",
	}
	for _, tool := range monthlyTools {
		f := &monthlyFake{}
		a := callMonthly(t, f.client(), tool, "2026-01-01", "2026-12-31")
		if got := spansOf(a); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: months = %v", tool, got)
		}
		for _, m := range a.Months {
			if want := summaryFrom(m.T1); string(m.Data) != want || m.Error != "" || m.Note != "" {
				t.Errorf("%s %s: data %s, error %q, note %q", tool, m.Month, m.Data, m.Error, m.Note)
			}
		}
		if string(a.Total) != summaryFrom("2026-01-01") || a.TotalError != "" || a.MissingMonths != nil {
			t.Errorf("%s: total %s, %q, missing %v", tool, a.Total, a.TotalError, a.MissingMonths)
		}
		if len(f.periods) != 13 {
			t.Errorf("%s: %d FUDO requests, want 12 months and the total", tool, len(f.periods))
		}
	}
}

// Each month of sales ends at the instant where the next one starts, and the
// offset follows the clock changes of Santiago (April and September).
func TestByMonth_salesMonthsTouchWithoutOverlap(t *testing.T) {
	f := &monthlyFake{}
	callMonthly(t, f.client(), "get_sales_summary", "2026-01-01", "2026-12-31")
	byStart := map[string]string{}
	var total period
	for _, p := range f.periods {
		if p.from == "2026-01-01T03:00:00.000Z" && p.to == "2027-01-01T03:00:00.000Z" {
			total = p
			continue
		}
		if _, twice := byStart[p.from]; twice {
			t.Errorf("month from %s requested twice", p.from)
		}
		byStart[p.from] = p.to
	}
	if total == (period{}) || len(byStart) != 12 {
		t.Fatalf("total %v, %d months", total, len(byStart))
	}
	at := total.from
	for range 12 {
		next, ok := byStart[at]
		if !ok {
			t.Fatalf("no month starts at %s", at)
		}
		at = next
	}
	if at != total.to {
		t.Errorf("months end at %s, period ends at %s", at, total.to)
	}
	for _, start := range []string{"2026-04-01T03:00:00.000Z", "2026-05-01T04:00:00.000Z", "2026-09-01T04:00:00.000Z", "2026-10-01T03:00:00.000Z"} {
		if _, ok := byStart[start]; !ok {
			t.Errorf("no month starts at %s", start)
		}
	}
}

func TestMonthSpans(t *testing.T) {
	today := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		t1, t2 string
		want   []monthSpan
	}{
		"leap February":                  {"2024-02-01", "2024-03-31", []monthSpan{{"2024-02", "2024-02-01", "2024-02-29", ""}, {"2024-03", "2024-03-01", "2024-03-31", ""}}},
		"February":                       {"2025-02-01", "2025-02-28", []monthSpan{{"2025-02", "2025-02-01", "2025-02-28", ""}}},
		"day missing in a leap February": {"2024-02-01", "2024-02-28", []monthSpan{{"2024-02", "2024-02-01", "2024-02-28", noteCut}}},
		"cut on both sides, over a year": {"2025-12-31", "2026-02-01", []monthSpan{
			{"2025-12", "2025-12-31", "2025-12-31", noteCut}, {"2026-01", "2026-01-01", "2026-01-31", ""}, {"2026-02", "2026-02-01", "2026-02-01", noteCut}}},
		"inside one month":    {"2026-05-10", "2026-05-12", []monthSpan{{"2026-05", "2026-05-10", "2026-05-12", noteCut}}},
		"in progress, future": {"2026-06-01", "2026-07-31", []monthSpan{{"2026-06", "2026-06-01", "2026-06-30", noteInProgress}, {"2026-07", "2026-07-01", "2026-07-31", noteFuture}}},
		"cut today":           {"2026-06-01", "2026-06-15", []monthSpan{{"2026-06", "2026-06-01", "2026-06-15", noteCut + "; " + noteInProgress}}},
		"cut before today":    {"2026-06-01", "2026-06-14", []monthSpan{{"2026-06", "2026-06-01", "2026-06-14", noteCut}}},
		"rest of this month":  {"2026-06-16", "2026-06-30", []monthSpan{{"2026-06", "2026-06-16", "2026-06-30", noteCut + "; " + noteFuture}}},
	}
	for name, tc := range cases {
		from, _ := parseDate(tc.t1)
		to, _ := parseDate(tc.t2)
		if got := monthSpans(from, to, today); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// At 01:00 UTC on the first of June it is still the 31st of May in Santiago.
func TestByMonth_monthInProgressFollowsSantiago(t *testing.T) {
	withNow(t, time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC))
	a := callMonthly(t, (&monthlyFake{}).client(), "get_expenses_summary", "2026-05-01", "2026-06-30")
	if a.Months[0].Note != noteInProgress || a.Months[1].Note != noteFuture {
		t.Errorf("notes = %q, %q", a.Months[0].Note, a.Months[1].Note)
	}
}

func TestByMonth_oneMonthNeedsOneRequest(t *testing.T) {
	for _, tool := range monthlyTools {
		f := &monthlyFake{}
		a := callMonthly(t, f.client(), tool, "2026-02-01", "2026-02-28")
		if len(f.periods) != 1 || len(a.Months) != 1 || string(a.Total) != string(a.Months[0].Data) {
			t.Errorf("%s: %d requests, %d months, total %s", tool, len(f.periods), len(a.Months), a.Total)
		}
	}
}

func TestByMonth_failedMonthIsNamedAndHasNoData(t *testing.T) {
	for name, bad := range map[string]func() ([]byte, error){
		"error":        func() ([]byte, error) { return nil, errors.New("fudo: HTTP 500") },
		"empty answer": func() ([]byte, error) { return nil, nil },
		"not JSON":     func() ([]byte, error) { return []byte("<html>"), nil },
		"no summary":   func() ([]byte, error) { return []byte(`{"data":null}`), nil },
		"no figure":    func() ([]byte, error) { return []byte(`{"totals":null,"data":{"attributes":{}}}`), nil },
		"null":         func() ([]byte, error) { return []byte(" null\n"), nil },
	} {
		for _, tool := range monthlyTools {
			f := &monthlyFake{answer: func(day string) ([]byte, error) {
				if day == "2026-02-01" {
					return bad()
				}
				return []byte(emptySummary), nil
			}}
			a := callMonthly(t, f.client(), tool, "2026-01-01", "2026-03-31")
			if len(a.Months) != 3 || a.Months[1].Error == "" || a.Months[1].Data != nil {
				t.Errorf("%s, %s: months = %+v", tool, name, a.Months)
			}
			if a.Months[0].Error != "" || a.Months[2].Error != "" || a.Total == nil {
				t.Errorf("%s, %s: the other months must stay", tool, name)
			}
			if !reflect.DeepEqual(a.MissingMonths, []string{"2026-02"}) {
				t.Errorf("%s, %s: missing = %v", tool, name, a.MissingMonths)
			}
		}
	}
}

func TestByMonth_failedTotalIsNamed(t *testing.T) {
	var n atomic.Int64
	f := &monthlyFake{answer: func(string) ([]byte, error) {
		if n.Add(1) == 3 { // the total is the last request
			return nil, errors.New("fudo: HTTP 500")
		}
		return []byte(emptySummary), nil
	}}
	monthConcurrencyForTest(t, 1)
	a := callMonthly(t, f.client(), "get_sales_summary", "2026-01-01", "2026-02-28")
	if a.Total != nil || a.TotalError == "" || a.MissingMonths != nil {
		t.Errorf("total %s, error %q, missing %v", a.Total, a.TotalError, a.MissingMonths)
	}
}

func TestByMonth_emptyMonthKeepsTheAnswerOfFudo(t *testing.T) {
	const zero = `{"payments":[],"totals":[],"salesCount":0}`
	f := &monthlyFake{answer: func(string) ([]byte, error) { return []byte(zero), nil }}
	a := callMonthly(t, f.client(), "get_sales_summary", "2026-01-01", "2026-02-28")
	for _, m := range a.Months {
		if string(m.Data) != zero || m.Error != "" {
			t.Errorf("%s: %s, %q", m.Month, m.Data, m.Error)
		}
	}
}

func TestByMonth_allMonthsFailed(t *testing.T) {
	boom := errors.New("boom")
	f := &monthlyFake{answer: func(string) ([]byte, error) { return nil, boom }}
	for _, tool := range monthlyTools {
		_, err := toolNamed(t, All(f.client()), tool).Handler(context.Background(), map[string]any{"t1": "2026-01-01", "t2": "2026-03-31", "group_by": "month"})
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v", tool, err)
		}
	}
}

// A rate limit already cost minutes of waiting in the client: the months left
// are not requested, and each one is named.
func TestByMonth_rateLimitStopsNewRequests(t *testing.T) {
	monthConcurrencyForTest(t, 1)
	for _, stop := range []error{&fudo.RateLimitError{}, fudo.ErrUnauthorized} {
		f := &monthlyFake{answer: func(day string) ([]byte, error) {
			if day == "2026-03-01" {
				return nil, stop
			}
			return []byte(emptySummary), nil
		}}
		a := callMonthly(t, f.client(), "get_expenses_summary", "2026-01-01", "2026-12-31")
		if len(f.periods) != 3 {
			t.Errorf("%v: %d requests, want 3", stop, len(f.periods))
		}
		if len(a.Months) != 12 || len(a.MissingMonths) != 10 || a.MissingMonths[0] != "2026-03" || a.TotalError == "" {
			t.Errorf("%v: %d months, missing %v, total error %q", stop, len(a.Months), a.MissingMonths, a.TotalError)
		}
	}
}

// The client gives a refused login as a plain error: the count of failures must
// stop the call, or each month would try the login again.
func TestByMonth_refusedLoginIsNotRepeatedForEachMonth(t *testing.T) {
	var logins atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/authenticate" {
			t.Errorf("request %s without a login", r.URL.Path)
		}
		logins.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	client := fudo.New(srv.URL, "u", "p", 5*time.Second)
	_, err := toolNamed(t, All(client), "get_sales_summary").Handler(context.Background(), map[string]any{"t1": "2025-01-01", "t2": "2026-12-31", "group_by": "month"})
	if err == nil || !strings.Contains(err.Error(), "authenticate returned 401") {
		t.Errorf("err = %v", err)
	}
	if most := int64(maxMonthFailures + monthConcurrency - 1); logins.Load() > most {
		t.Errorf("%d logins, want at most %d", logins.Load(), most)
	}
}

func TestByMonth_twoFailuresDoNotStopTheOtherMonths(t *testing.T) {
	f := &monthlyFake{answer: func(day string) ([]byte, error) {
		if day == "2026-02-01" || day == "2026-03-01" {
			return nil, errors.New("fudo: HTTP 500")
		}
		return []byte(emptySummary), nil
	}}
	a := callMonthly(t, f.client(), "get_sales_summary", "2026-01-01", "2026-12-31")
	if len(f.periods) != 13 || !reflect.DeepEqual(a.MissingMonths, []string{"2026-02", "2026-03"}) || a.Total == nil {
		t.Errorf("%d requests, missing %v, total %s", len(f.periods), a.MissingMonths, a.Total)
	}
}

// The caller must see the error that stopped the call, not the first one.
func TestByMonth_allMonthsFailedNamesTheErrorThatStopped(t *testing.T) {
	monthConcurrencyForTest(t, 1)
	f := &monthlyFake{answer: func(day string) ([]byte, error) {
		if day == "2026-01-01" {
			return nil, errors.New("fudo: HTTP 500")
		}
		return nil, &fudo.RateLimitError{}
	}}
	_, err := toolNamed(t, All(f.client()), "get_sales_summary").Handler(context.Background(), map[string]any{"t1": "2026-01-01", "t2": "2026-06-30", "group_by": "month"})
	if !errors.Is(err, fudo.ErrRateLimit) {
		t.Errorf("err = %v, want the rate limit", err)
	}
}

func TestByMonth_boundedConcurrency(t *testing.T) {
	var running, highest atomic.Int64
	f := &monthlyFake{answer: func(string) ([]byte, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			h := highest.Load()
			if n <= h || highest.CompareAndSwap(h, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		return []byte(emptySummary), nil
	}}
	callMonthly(t, f.client(), "get_sales_summary", "2025-01-01", "2026-12-31")
	if highest.Load() > 3 {
		t.Errorf("%d requests at the same time, want at most 3", highest.Load())
	}
	if len(f.periods) != 25 {
		t.Errorf("%d requests for 24 months, want 25", len(f.periods))
	}
}

func TestByMonth_refusesWithoutRequest(t *testing.T) {
	f := &monthlyFake{}
	for name, args := range map[string]map[string]any{
		"25 months":     {"t1": "2024-12-31", "t2": "2026-12-01", "group_by": "month"},
		"unknown value": {"t1": "2026-01-01", "t2": "2026-03-31", "group_by": "week"},
		"not a text":    {"t1": "2026-01-01", "t2": "2026-03-31", "group_by": []any{"month"}},
		"bad date":      {"t1": "01/01/2026", "t2": "2026-03-31", "group_by": "month"},
		"wrong order":   {"t1": "2026-03-31", "t2": "2026-01-01", "group_by": "month"},
	} {
		for _, tool := range monthlyTools {
			if out, err := toolNamed(t, All(f.client()), tool).Handler(context.Background(), args); err == nil {
				t.Errorf("%s, %s: no error, got %s", tool, name, out)
			}
		}
	}
	if len(f.periods) != 0 {
		t.Errorf("%d FUDO requests", len(f.periods))
	}
}

func TestByMonth_passesDateTypeOn(t *testing.T) {
	client := &mockClient{getFunc: func(_ context.Context, _ string, q url.Values) ([]byte, error) {
		if q.Get("dateType") != "m" || q.Get("dc") != "0" {
			t.Errorf("query = %v", q)
		}
		return []byte(emptySummary), nil
	}}
	args := map[string]any{"t1": "2026-01-01", "t2": "2026-02-28", "group_by": "month", "date_type": "m"}
	if _, err := toolNamed(t, All(client), "get_sales_summary").Handler(context.Background(), args); err != nil {
		t.Error(err)
	}
}

// Without group_by the answer of FUDO comes back byte for byte.
func TestSummaries_withoutGroupByAreUnchanged(t *testing.T) {
	const raw = "{ \"b\": 1.0,\n \"a\": \"2\" }\n"
	for _, tool := range monthlyTools {
		f := &monthlyFake{answer: func(string) ([]byte, error) { return []byte(raw), nil }}
		out, err := toolNamed(t, All(f.client()), tool).Handler(context.Background(), map[string]any{"t1": "2026-01-01", "t2": "2026-03-31"})
		if err != nil || out != raw || len(f.periods) != 1 {
			t.Errorf("%s: %q, %v, %d requests", tool, out, err, len(f.periods))
		}
	}
}

func TestByMonth_deadlineOfTheRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/authenticate" {
			_, _ = w.Write([]byte(`{"token":"t"}`))
			return
		}
		if strings.HasPrefix(r.URL.Query().Get("t1"), "2026-01") {
			_, _ = w.Write([]byte(emptySummary))
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	client := fudo.New(srv.URL, "u", "p", 5*time.Second)
	defs := Limit(All(client), Limits{MaxCalls: 1, Deadline: time.Now().Add(300 * time.Millisecond)})
	start := time.Now()
	out, err := toolNamed(t, defs, "get_sales_summary").Handler(context.Background(), map[string]any{"t1": "2026-01-01", "t2": "2026-12-31", "group_by": "month"})
	if err == nil || !strings.HasPrefix(err.Error(), MarkerDeadline) {
		t.Errorf("out = %s, err = %v, want the deadline marker", out, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("stopped after %s", d)
	}
}

func TestByMonth_cancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &monthlyFake{answer: func(string) ([]byte, error) { cancel(); return nil, ctx.Err() }}
	_, err := toolNamed(t, All(f.client()), "get_sales_summary").Handler(ctx, map[string]any{"t1": "2026-01-01", "t2": "2026-12-31", "group_by": "month"})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if len(f.periods) > monthConcurrency {
		t.Errorf("%d requests after the cancellation", len(f.periods))
	}
}

// A month that succeeds while the call is cancelled starts no other request.
func TestByMonth_noRequestAfterCancellation(t *testing.T) {
	monthConcurrencyForTest(t, 1)
	args := map[string]any{"t1": "2026-01-01", "t2": "2026-12-31", "group_by": "month"}
	ctx, cancel := context.WithCancel(context.Background())
	f := &monthlyFake{answer: func(string) ([]byte, error) { cancel(); return []byte(emptySummary), nil }}
	for want := 1; want <= 2; want++ { // the second call starts already cancelled
		_, err := toolNamed(t, All(f.client()), "get_sales_summary").Handler(ctx, args)
		if !errors.Is(err, context.Canceled) || len(f.periods) != 1 {
			t.Errorf("call %d: err = %v, %d requests, want 1", want, err, len(f.periods))
		}
	}
}

func monthConcurrencyForTest(t *testing.T, n int) {
	t.Helper()
	old := monthConcurrency
	monthConcurrency = n
	t.Cleanup(func() { monthConcurrency = old })
}
