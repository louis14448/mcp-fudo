package web

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/louisbiancherin/mcp-fudo/internal/engine"
	"github.com/louisbiancherin/mcp-fudo/internal/report"
)

// fakeEngine waits for a result, or for the Stop button.
type fakeEngine struct {
	check   error
	results chan engine.Result
	got     engine.Request
	crash   bool
	calls   int            // data calls made at once, 1 if zero
	onStop  *engine.Result // returned after Stop, as a run that had just ended
}

func (f *fakeEngine) Name() string { return "fake" }
func (f *fakeEngine) Check() error { return f.check }
func (f *fakeEngine) Run(ctx context.Context, req engine.Request, onCall func(engine.Call)) engine.Result {
	f.got = req
	if f.crash {
		panic("boom")
	}
	for i := range max(f.calls, 1) {
		onCall(engine.Call{Tool: "get_sales", Args: "group_by=product", Number: i + 1})
	}
	select {
	case r := <-f.results:
		return r
	case <-ctx.Done():
		if f.onStop != nil {
			return *f.onStop
		}
		return engine.Result{Status: engine.Stopped}
	}
}

type testApp struct {
	*App
	engine *fakeEngine
	dir    string
	url    string
	client *http.Client // has the cookie once open is called
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	host := srv.Listener.Addr().String()
	fake := &fakeEngine{results: make(chan engine.Result, 1)}
	dir := filepath.Join(t.TempDir(), "r")
	app := New(Options{Host: host, Engine: fake, Store: report.NewStore(dir, []string{"false"}),
		Limits: Limits{MaxUSD: 1, MaxCalls: 25, MaxTime: time.Minute}, Models: []string{"sonnet", "opus"}, Model: "opus"})
	srv.Config.Handler = app
	srv.Start()
	t.Cleanup(func() { app.Close(); srv.Close() })
	jar, _ := cookiejar.New(nil)
	return &testApp{App: app, engine: fake, dir: dir, url: srv.URL, client: &http.Client{Jar: jar}}
}

func (a *testApp) open(t *testing.T) *testApp {
	t.Helper()
	res, err := a.client.Get(a.NewLink())
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Request.URL.Path != "/" || res.Request.URL.RawQuery != "" {
		t.Fatalf("link led to %s, status %d", res.Request.URL, res.StatusCode)
	}
	return a
}

// do sends a request as the page does, then applies change.
func (a *testApp) do(t *testing.T, method, path, body string, change func(*http.Request)) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, a.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", a.url)
		req.Header.Set("Content-Type", "application/json")
	}
	if change != nil {
		change(req)
	}
	res, err := a.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

const question = `{"question":" Ventes ? ","model":"sonnet"}`

// wait follows the events until want is true.
func (a *testApp) wait(t *testing.T, want func(state) bool) state {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.url+"/api/events", nil)
	res, err := a.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() {
		data, found := strings.CutPrefix(lines.Text(), "data: ")
		if !found {
			continue
		}
		var s state
		if err := json.Unmarshal([]byte(data), &s); err != nil {
			t.Fatal(err)
		}
		if want(s) {
			return s
		}
	}
	t.Fatal("the expected state did not come")
	return state{}
}

func ended(s state) bool { return s.Phase == phaseIdle && s.Outcome != "" }

func TestAccess_Refused(t *testing.T) {
	a := newTestApp(t)
	paths := []string{"/", "/static/app.js", "/api/events", "/api/reports", "/api/reports/x.html", "/reports/x.html", "/open", "/open?key=wrong", "/open?key="}
	for _, p := range paths {
		if code, _ := a.do(t, "GET", p, "", nil); code != http.StatusForbidden {
			t.Errorf("GET %s without a key = %d, want 403", p, code)
		}
	}
	for _, p := range []string{"/api/run", "/api/stop", "/open"} {
		if code, _ := a.do(t, "POST", p, question, nil); code != http.StatusForbidden {
			t.Errorf("POST %s without a key = %d, want 403", p, code)
		}
	}

	link := a.NewLink()
	wrong := strings.Replace(link, "key=", "key=0", 1)
	if res, err := http.Get(wrong); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("wrong key: %v, %v", res.StatusCode, err)
	}
	if res, err := a.client.Get(link); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("right key after a wrong one: %v, %v", res.StatusCode, err)
	}
	if res, err := http.Get(link); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("reused key: %v, %v", res.StatusCode, err)
	}
	// A key that was replaced before its use is dead too.
	old := a.NewLink()
	a.NewLink()
	if res, err := http.Get(old); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("replaced key: %v, %v", res.StatusCode, err)
	}
	// A pending link does not disconnect the browser; a used one does.
	if code, _ := a.do(t, "GET", "/", "", nil); code != http.StatusOK {
		t.Errorf("first browser = %d", code)
	}
	if res, err := http.Get(a.NewLink()); err != nil || res.StatusCode != http.StatusForbidden { // no cookie jar: / is refused
		t.Errorf("second browser: %v, %v", res.StatusCode, err)
	}
	for _, path := range []string{"/", "/api/reports/x.html"} {
		if code, _ := a.do(t, "GET", path, "", nil); code != http.StatusForbidden {
			t.Errorf("GET %s from the first browser after another used a link = %d, want 403", path, code)
		}
	}
}

func TestAccess_NewSessionEndsTheLiveEvents(t *testing.T) {
	a := newTestApp(t).open(t)
	res, err := a.client.Get(a.url + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	ended := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, res.Body); ended <- err }()
	select {
	case <-ended:
		t.Fatal("the events ended too early")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := http.Get(a.NewLink()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil { // a clean end lets the page reconnect with a new cookie
			t.Errorf("events ended with %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Error("the former browser still receives the events")
	}
}

func TestAccess_ForeignHostAndOrigin(t *testing.T) {
	a := newTestApp(t).open(t)
	port := strings.TrimPrefix(a.url, "http://127.0.0.1")
	for name, change := range map[string]func(*http.Request){
		"foreign host":        func(r *http.Request) { r.Host = "evil.example" + port },
		"localhost":           func(r *http.Request) { r.Host = "localhost" + port },
		"other port":          func(r *http.Request) { r.Host = "127.0.0.1:1" },
		"foreign origin":      func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") },
		"null origin":         func(r *http.Request) { r.Header.Set("Origin", "null") },
		"origin, other port":  func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") },
		"origin, longer name": func(r *http.Request) { r.Header.Set("Origin", a.url+".evil.example") },
		"https origin":        func(r *http.Request) { r.Header.Set("Origin", strings.Replace(a.url, "http", "https", 1)) },
	} {
		for path, method := range map[string]string{"/": "GET", "/api/reports/x.html": "GET", "/api/stop": "POST"} {
			if code, _ := a.do(t, method, path, "", change); code != http.StatusForbidden {
				t.Errorf("%s, %s %s = %d, want 403", name, method, path, code)
			}
		}
	}
	if code, _ := a.do(t, "POST", "/api/run", question, func(r *http.Request) { r.Header.Del("Origin") }); code != http.StatusForbidden {
		t.Errorf("POST without origin = %d, want 403", code)
	}
	if a.engine.got.Question != "" {
		t.Error("a refused request started a run")
	}
}

func TestAccess_Cookie(t *testing.T) {
	a := newTestApp(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(a.NewLink())
	if err != nil {
		t.Fatal(err)
	}
	c := res.Cookies()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" || len(c) != 1 ||
		!c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode || len(c[0].Value) != 64 || strings.Contains(a.NewLink(), c[0].Value) {
		t.Errorf("status %d, cookies %+v", res.StatusCode, c)
	}
}

func TestRun_ReportIsSavedListedAndServed(t *testing.T) {
	a := newTestApp(t).open(t)
	if code, body := a.do(t, "GET", "/api/reports", "", nil); code != 200 || strings.TrimSpace(body) != "[]" {
		t.Errorf("empty list = %d %s", code, body)
	}
	if code, body := a.do(t, "POST", "/api/run", question, nil); code != http.StatusAccepted {
		t.Fatalf("run = %d %s", code, body)
	}
	s := a.wait(t, func(s state) bool { return s.Calls == 1 })
	if s.Phase != phaseRunning || s.Question != "Ventes ?" || len(s.Steps) != 1 || s.Steps[0].Title != "Ventes" || s.MaxCalls != 25 {
		t.Errorf("state = %+v", s)
	}
	if code, body := a.do(t, "POST", "/api/run", question, nil); code != http.StatusConflict || !strings.Contains(body, "déjà en cours") {
		t.Errorf("second run = %d %s", code, body)
	}

	raw := json.RawMessage(`{"title":"Ventes <b>","period":"","summary":"S","complete":true,"blocks":[],"notes":[]}`)
	content, err := report.ParseContent(raw)
	if err != nil {
		t.Fatal(err)
	}
	a.engine.results <- engine.Result{Status: engine.Complete, Content: content, Raw: raw, CostUSD: new(0.3), EndedAt: time.Now()}
	s = a.wait(t, ended)
	if s.Outcome != outcomeComplete || s.CostUSD == nil || *s.CostUSD != 0.3 || s.Report == nil || s.Report.PDF != "" || s.Report.PDFError == "" {
		t.Fatalf("state = %+v", s)
	}
	if got := a.engine.got; got.Model != "sonnet" || got.MaxCalls != 25 || got.MaxUSD != 1 || got.MaxTime != time.Minute {
		t.Errorf("request = %+v", got)
	}
	var list []report.Entry
	_, body := a.do(t, "GET", "/api/reports", "", nil)
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 1 || list[0].HTML != s.Report.HTML {
		t.Fatalf("list = %s, %v", body, err)
	}

	res, err := a.client.Get(a.url + "/reports/" + url.PathEscape(list[0].HTML))
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), "Ventes &lt;b&gt;") || res.Header.Get("Content-Security-Policy") != reportPolicy ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Errorf("report = %d, headers %v", res.StatusCode, res.Header)
	}
	trace := strings.TrimSuffix(list[0].HTML, ".html") + ".json"
	for _, name := range []string{trace, "x.html", "..%2F..%2Fetc%2Fpasswd", "%2Fetc%2Fpasswd"} {
		if code, _ := a.do(t, "GET", "/reports/"+name, "", nil); code != http.StatusNotFound {
			t.Errorf("GET /reports/%s = %d, want 404", name, code)
		}
	}
}

func TestRun_FailedAndStoppedLeaveNoFile(t *testing.T) {
	a := newTestApp(t).open(t)
	a.engine.results <- engine.Result{Status: engine.Failed, Reason: "Raison."}
	a.do(t, "POST", "/api/run", question, nil)
	if s := a.wait(t, ended); s.Outcome != outcomeFailed || s.Message != "Raison." || s.Question != "Ventes ?" {
		t.Errorf("state = %+v", s)
	}
	a.do(t, "POST", "/api/run", question, nil)
	a.wait(t, func(s state) bool { return s.Phase == phaseRunning })
	a.do(t, "POST", "/api/stop", "", nil)
	if s := a.wait(t, ended); s.Outcome != outcomeStopped || s.Question != "Ventes ?" {
		t.Errorf("state = %+v", s)
	}
	if files, err := os.ReadDir(a.dir); err != nil || len(files) != 0 {
		t.Errorf("files = %v, %v", files, err)
	}
}

func TestRun_CrashIsAFailure(t *testing.T) {
	a := newTestApp(t).open(t)
	a.engine.crash = true
	a.do(t, "POST", "/api/run", question, nil)
	if s := a.wait(t, ended); s.Outcome != outcomeFailed || !strings.Contains(s.Message, "erreur interne") {
		t.Errorf("state = %+v", s)
	}
}

func TestRun_StopJustAfterTheEndLeavesNoFile(t *testing.T) {
	a := newTestApp(t).open(t)
	a.engine.onStop = &engine.Result{Status: engine.Partial, Reason: "Limite.", EndedAt: time.Now()}
	a.do(t, "POST", "/api/run", question, nil)
	a.wait(t, func(s state) bool { return s.Calls == 1 })
	a.do(t, "POST", "/api/stop", "", nil)
	if s := a.wait(t, ended); s.Outcome != outcomeStopped || s.Report != nil {
		t.Errorf("state = %+v", s)
	}
	if files, err := os.ReadDir(a.dir); err != nil || len(files) != 0 {
		t.Errorf("files = %v, %v", files, err)
	}
}

func TestRun_PartialWithoutContent(t *testing.T) {
	a := newTestApp(t).open(t)
	a.engine.results <- engine.Result{Status: engine.Partial, Reason: "Limite.", EndedAt: time.Now()}
	a.do(t, "POST", "/api/run", question, nil)
	s := a.wait(t, ended)
	if s.Outcome != outcomePartial || s.Message != "Limite." || s.Report == nil || s.Report.Status != report.StatusPartial {
		t.Errorf("state = %+v", s)
	}
}

func TestRun_Refused(t *testing.T) {
	a := newTestApp(t).open(t)
	for body, want := range map[string]int{
		`{`:                                  400,
		`{"question":"  ","model":"sonnet"}`: 400,
		`{"question":"a","model":"--evil"}`:  400,
		`{"question":"` + strings.Repeat("é", maxQuestion+1) + `","model":"sonnet"}`: 400,
		`{"question":"a","model":"sonnet"` + strings.Repeat(" ", maxBody) + `}`:      400,
	} {
		if code, _ := a.do(t, "POST", "/api/run", body, nil); code != want {
			t.Errorf("run %.60s = %d, want %d", body, code, want)
		}
	}
	if code, _ := a.do(t, "POST", "/api/run", question, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); code != 415 {
		t.Errorf("text/plain = %d", code)
	}
	a.engine.check = errors.New("claude est introuvable")
	if code, body := a.do(t, "POST", "/api/run", question, nil); code != 503 || !strings.Contains(body, "Claude est introuvable.") {
		t.Errorf("missing claude = %d %s", code, body)
	}
	a.engine.check = nil
	if err := os.WriteFile(a.dir, nil, 0o600); err != nil { // a file in place of the folder
		t.Fatal(err)
	}
	if code, body := a.do(t, "POST", "/api/run", question, nil); code != 503 || !strings.Contains(body, "dossier des rapports") {
		t.Errorf("bad folder = %d %s", code, body)
	}
}

func TestClose_StopsTheRun(t *testing.T) {
	a := newTestApp(t).open(t)
	a.do(t, "POST", "/api/run", question, nil)
	done := make(chan struct{})
	go func() { a.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs")
	}
	if err := a.runner.start("q", "sonnet"); err == nil {
		t.Error("a run started after Close")
	}
}

// answer runs one question to its end and returns its report.
func (a *testApp) answer(t *testing.T, raw string) report.Entry {
	t.Helper()
	content, err := report.ParseContent([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if code, body := a.do(t, "POST", "/api/run", question, nil); code != http.StatusAccepted {
		t.Fatalf("run = %d %s", code, body)
	}
	a.engine.results <- engine.Result{Status: engine.Complete, Content: content, Raw: []byte(raw), EndedAt: time.Now()}
	s := a.wait(t, ended)
	if s.Report == nil {
		t.Fatalf("state = %+v", s)
	}
	return *s.Report
}

type reading struct {
	Entry  report.Entry
	Report struct {
		Title    string
		Sections []struct{ Paragraphs []string }
	}
}

func TestReport_ContentIsServedAsText(t *testing.T) {
	a := newTestApp(t).open(t)
	evil := `</script><script>alert(1)</script>"><img src=x onerror=alert(1)>`
	quoted, _ := json.Marshal(evil)
	e := a.answer(t, `{"title":`+string(quoted)+`,"period":"","summary":"","complete":true,"notes":[],
		"blocks":[{"type":"text","heading":"","paragraphs":[`+string(quoted)+`]}]}`)
	res, err := a.client.Get(a.url + "/api/reports/" + url.PathEscape(e.HTML))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var got reading
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || got.Entry.HTML != e.HTML || got.Entry.Question != "Ventes ?" || got.Report.Title != evil ||
		len(got.Report.Sections) != 1 || got.Report.Sections[0].Paragraphs[0] != evil {
		t.Errorf("report = %d %+v", res.StatusCode, got)
	}
	if h := res.Header; !strings.HasPrefix(h.Get("Content-Type"), "application/json") || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Security-Policy") != appPolicy {
		t.Errorf("headers = %v", h)
	}
}

func TestReport_Refused(t *testing.T) {
	a := newTestApp(t).open(t)
	e := a.answer(t, `{"title":"T","period":"","summary":"S","complete":true,"notes":[],"blocks":[]}`)
	base := strings.TrimSuffix(e.HTML, ".html")
	if err := os.WriteFile(filepath.Join(a.dir, "alone.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{base, base + ".json", base + ".pdf", "alone.html", "x.html", "%25", "%C3%A9t%C3%A9%20.html", "%FF",
		"..%2F" + e.HTML, ".%2F" + e.HTML, "%2Fetc%2Fpasswd"} {
		if code, body := a.do(t, "GET", "/api/reports/"+name, "", nil); code != http.StatusNotFound || strings.Contains(body, "sections") {
			t.Errorf("GET /api/reports/%s = %d %s, want 404", name, code, body)
		}
	}
	if code, _ := a.do(t, "POST", "/api/reports/"+e.HTML, "{}", nil); code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", code)
	}

	// A damaged content is an error, not an empty report.
	path := filepath.Join(a.dir, base+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var trace map[string]any
	if err := json.Unmarshal(data, &trace); err != nil {
		t.Fatal(err)
	}
	trace["content"] = "damaged"
	data, _ = json.Marshal(trace)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, body := a.do(t, "GET", "/api/reports/"+e.HTML, "", nil); code != http.StatusInternalServerError || !strings.Contains(body, "HTML") {
		t.Errorf("damaged report = %d %s", code, body)
	}
}

func TestRun_Steps(t *testing.T) {
	a := newTestApp(t).open(t)
	a.engine.calls = 27 // calls refused past the cap are told too
	summary := `{"title":"T","period":"","summary":"S","complete":true,"notes":[],"blocks":[]}`
	a.answer(t, summary)
	// A page opened late gets every step.
	s := a.wait(t, ended)
	if len(s.Steps) != 27 || s.Calls != 27 {
		t.Fatalf("%d steps, %d calls, want 27", len(s.Steps), s.Calls)
	}
	for i, step := range s.Steps {
		if step.Title != "Ventes" || step.Detail != "group_by=product" || step.AtMS < 0 || (i > 0 && step.AtMS < s.Steps[i-1].AtMS) {
			t.Errorf("step %d = %+v", i, step)
		}
	}
	a.engine.calls = 1
	a.answer(t, summary)
	if s = a.wait(t, ended); len(s.Steps) != 1 {
		t.Errorf("the next run has %d steps, want 1", len(s.Steps))
	}
}

// The policy of the page refuses inline code; this refuses what would turn a
// text of the model into HTML.
func TestScripts_NoHTMLInsertion(t *testing.T) {
	a := newTestApp(t).open(t)
	for _, name := range []string{"app.js", "report.js", "chart.js", "theme.js"} {
		res, err := a.client.Get(a.url + "/static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		// A browser refuses a module of another type.
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") {
			t.Errorf("%s = %d %s", name, res.StatusCode, res.Header.Get("Content-Type"))
		}
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function",
			"DOMParser", "createContextualFragment", "srcdoc", "setHTML", "https://"} {
			if strings.Contains(string(data), bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
	}
}

// The font comes from the app, with its license.
func TestFont(t *testing.T) {
	a := newTestApp(t).open(t)
	for name, start := range map[string]string{"inter.woff2": "wOF2", "inter-license.txt": "Copyright"} {
		if code, body := a.do(t, "GET", "/static/"+name, "", nil); code != 200 || !strings.HasPrefix(body, start) {
			t.Errorf("%s = %d %.20q", name, code, body)
		}
	}
	if !strings.Contains(appPolicy, "font-src 'self';") {
		t.Errorf("policy = %s", appPolicy)
	}
}

func TestIndex(t *testing.T) {
	a := newTestApp(t).open(t)
	code, body := a.do(t, "GET", "/", "", nil)
	if code != 200 || !strings.Contains(body, `<option value="opus" selected>Opus</option>`) {
		t.Errorf("index = %d %s", code, body)
	}
	for _, bad := range []string{"http://", "https://", "<script>", "onclick", "style="} {
		if strings.Contains(body, bad) {
			t.Errorf("index contains %q", bad)
		}
	}
}
