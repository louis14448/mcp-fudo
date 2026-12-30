package report

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeChrome writes a small PDF to the --print-to-pdf path.
var fakeChrome = []string{"sh", "-c", `for a in "$@"; do case "$a" in --print-to-pdf=*) printf '%%PDF-1.4 x %%%%EOF' > "${a#--print-to-pdf=}";; esac; done`, "chrome"}

func save(t *testing.T, s *Store, tr Trace) Entry {
	t.Helper()
	e, err := s.Save(context.Background(), tr, parse(t, sample))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func names(t *testing.T, dir string) string {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		out = append(out, f.Name())
	}
	return strings.Join(out, " ")
}

func TestStore_SaveListOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "rapports")
	s := NewStore(dir, fakeChrome)
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	tr := testTrace()
	tr.Title = "Été : œufs & « tacos » 2026 !"
	tr.Content = json.RawMessage(`{"title":"x"}`)
	first := save(t, s, tr)
	second := save(t, s, tr)
	if first.HTML != "2026-12-30_1432_ete-oeufs-tacos-2026.html" || second.HTML != "2026-12-30_1432_ete-oeufs-tacos-2026-2.html" {
		t.Errorf("names = %s, %s", first.HTML, second.HTML)
	}
	if want := "2026-12-30_1432_ete-oeufs-tacos-2026-2.html 2026-12-30_1432_ete-oeufs-tacos-2026-2.json 2026-12-30_1432_ete-oeufs-tacos-2026-2.pdf " +
		"2026-12-30_1432_ete-oeufs-tacos-2026.html 2026-12-30_1432_ete-oeufs-tacos-2026.json 2026-12-30_1432_ete-oeufs-tacos-2026.pdf"; names(t, dir) != want {
		t.Errorf("files = %s", names(t, dir))
	}
	for _, name := range strings.Fields(names(t, dir)) {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v", name, info.Mode(), err)
		}
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("folder mode = %v, %v", info.Mode(), err)
	}

	tr.Title, tr.EndedAt = "Plus récent", tr.EndedAt.Add(time.Hour)
	save(t, s, tr)
	list, err := s.List()
	if err != nil || len(list) != 3 || list[0].Title != "Plus récent" || list[1].HTML != second.HTML || list[0].PDF == "" {
		t.Errorf("list = %+v, %v", list, err)
	}
	f, err := s.Open(first.PDF)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

func TestStore_OpenOnlyServesTheList(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "r")
	s := NewStore(dir, fakeChrome)
	e := save(t, s, testTrace())
	base := strings.TrimSuffix(e.HTML, ".html")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(root, "secret.html"), []byte("s"), 0o600))
	must(os.WriteFile(filepath.Join(dir, "alone.html"), []byte("s"), 0o600))
	must(os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0o600))
	// A link to a file outside the folder is not a report.
	data, err := os.ReadFile(filepath.Join(dir, base+".json"))
	must(err)
	must(os.WriteFile(filepath.Join(dir, "link.json"), data, 0o600))
	must(os.Symlink(filepath.Join(root, "secret.html"), filepath.Join(dir, "link.html")))

	for _, name := range []string{"", ".", "../secret.html", "alone.html", "link.html", base + ".json", "./" + e.HTML, "/etc/passwd", ".pdf"} {
		if f, err := s.Open(name); !errors.Is(err, os.ErrNotExist) {
			_ = f.Close()
			t.Errorf("Open(%q) = %v, want not exist", name, err)
		}
		if _, _, err := s.Read(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Read(%q) = %v, want not exist", name, err)
		}
	}
}

func TestStore_Read(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir, fakeChrome)
	tr := testTrace()
	tr.Content = json.RawMessage(sample)
	full := save(t, s, tr)
	entry, view, err := s.Read(full.HTML)
	if err != nil || entry != full || entry.Question != "Q ?" {
		t.Fatalf("entry = %+v, %v, want %+v", entry, err, full)
	}
	want, _ := json.Marshal(NewView(tr, parse(t, sample)))
	if got, _ := json.Marshal(view); string(got) != string(want) {
		t.Errorf("view = %s\nwant %s", got, want)
	}

	tr.Status, tr.PartialReason, tr.Content = StatusPartial, "Limite de temps atteinte.", nil
	minimal, err := s.Save(context.Background(), tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, view, err = s.Read(minimal.HTML); err != nil || view.PartialReason != tr.PartialReason || view.Sections[0].Heading != "Appels effectués" {
		t.Errorf("report without an answer = %+v, %v", view, err)
	}

	// Without content, a complete report is damaged: its file holds figures.
	tr.Status, tr.PartialReason = StatusComplete, ""
	for _, content := range []string{`"text"`, `{"title":1}`, `null`} {
		tr.Content = json.RawMessage(content)
		damaged := save(t, s, tr)
		if entry, _, err := s.Read(damaged.HTML); !errors.Is(err, ErrUnreadable) || entry.HTML != damaged.HTML {
			t.Errorf("content %s: %+v, %v, want ErrUnreadable", content, entry, err)
		}
	}
}

func TestStore_ReadLimitsTheCalls(t *testing.T) {
	s := NewStore(t.TempDir(), fakeChrome)
	tr := testTrace()
	tr.Status, tr.ToolCalls = StatusPartial, make([]ToolCall, maxCallRows+3)
	e, err := s.Save(context.Background(), tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, view, err := s.Read(e.HTML)
	if err != nil {
		t.Fatal(err)
	}
	calls := view.Sections[0]
	if len(calls.Table.Rows) != maxCallRows || !strings.Contains(strings.Join(calls.Paragraphs, " "), "Les 3 derniers appels ne sont pas affichés.") {
		t.Errorf("%d rows, %q", len(calls.Table.Rows), calls.Paragraphs)
	}
}

// The trace was written by the version before reports were read in the app.
func TestStore_ReadFormerTrace(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("testdata", "trace-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"a.json": data, "a.html": []byte("x")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry, view, err := NewStore(dir, fakeChrome).Read("a.html")
	if err != nil || entry.Title != "Ventes" || len(view.Sections) != 8 || view.CallsLine != "Appels aux données FUDO : 2, dont 1 en échec." {
		t.Errorf("former report = %+v, %+v, %v", entry, view, err)
	}
}

func TestStore_PDFFailureKeepsTheHTML(t *testing.T) {
	for name, chrome := range map[string][]string{
		"missing command": {"/nonexistent/chrome"},
		"failure":         {"false"},
		"no file":         {"true"},
		"not a PDF":       {"sh", "-c", `for a in "$@"; do case "$a" in --print-to-pdf=*) echo no > "${a#--print-to-pdf=}";; esac; done`, "chrome"},
		"cut PDF":         {"sh", "-c", `for a in "$@"; do case "$a" in --print-to-pdf=*) echo %PDF-1.4 > "${a#--print-to-pdf=}";; esac; done`, "chrome"},
		"crash after":     append([]string{"sh", "-c", fakeChrome[2] + "; exit 3"}, "chrome"),
		"timeout":         {"sh", "-c", "sleep 30 & wait", "chrome"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := NewStore(dir, chrome)
			s.timeout = 300 * time.Millisecond
			start := time.Now()
			e := save(t, s, testTrace())
			if e.PDF != "" || e.PDFError == "" {
				t.Errorf("entry = %+v, want a PDF error", e)
			}
			if time.Since(start) > 5*time.Second {
				t.Errorf("took %s", time.Since(start))
			}
			if want := "2026-12-30_1432_ventes.html 2026-12-30_1432_ventes.json"; names(t, dir) != want {
				t.Errorf("files = %s", names(t, dir))
			}
			list, err := s.List()
			if err != nil || len(list) != 1 || list[0].PDFError == "" {
				t.Errorf("list = %+v, %v", list, err)
			}
		})
	}
}

func TestStore_FailedTraceLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	tr := testTrace()
	tr.Content = []byte("{not json") // the trace cannot be encoded
	if _, err := NewStore(dir, fakeChrome).Save(context.Background(), tr, parse(t, sample)); err == nil {
		t.Fatal("Save must fail")
	}
	if got := names(t, dir); got != "" {
		t.Errorf("files left: %s", got)
	}
}

func TestStore_PDFWithAHelperLeftBehind(t *testing.T) {
	s := NewStore(t.TempDir(), []string{"sh", "-c", fakeChrome[2] + "; sleep 20 & exit 0", "chrome"})
	if e := save(t, s, testTrace()); e.PDF == "" {
		t.Errorf("valid PDF refused: %s", e.PDFError)
	}
}

func TestStore_PrepareRemovesOnlyOldLeftovers(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	for name, age := range map[string]time.Time{tempPrefix + "old": old, tempPrefix + "new.pdf": time.Now(), "mine.txt": old, ".tmp-other": old} {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chtimes(path, age, age)); err != nil {
			t.Fatal(err)
		}
	}
	if err := NewStore(dir, fakeChrome).Prepare(); err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, dir), tempPrefix+"new.pdf .tmp-other mine.txt"; got != want {
		t.Errorf("files = %s, want %s", got, want)
	}
}

func TestStore_PrepareFailsOnReadOnlyFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := NewStore(dir, fakeChrome).Prepare(); err == nil {
		t.Error("read-only folder accepted")
	}
	if err := NewStore(filepath.Join(dir, "x"), fakeChrome).Prepare(); err == nil {
		t.Error("folder that cannot be created accepted")
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"../../etc/passwd": "etc-passwd", "": "rapport", "日本": "rapport",
		strings.Repeat("ab ", 40): strings.TrimSuffix(strings.Repeat("ab-", 20), "-"),
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRealChrome prints the sample with the Chrome command given in the
// environment, to look at the result.
func TestRealChrome(t *testing.T) {
	dir := os.Getenv("REPORT_CHROME_DIR")
	if dir == "" {
		t.Skip("REPORT_CHROME_DIR is not set")
	}
	s := NewStore(dir, []string{"flatpak", "run", "com.google.Chrome"})
	if e := save(t, s, testTrace()); e.PDFError != "" {
		t.Error(e.PDFError)
	}
}
