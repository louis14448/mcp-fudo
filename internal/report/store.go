package report

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Store keeps the reports of one folder.
type Store struct {
	dir     string
	chrome  []string
	timeout time.Duration
	mu      sync.Mutex // one save at a time, so that names stay unique
}

// NewStore returns the store of dir. chrome is the command that prints PDFs.
func NewStore(dir string, chrome []string) *Store {
	return &Store{dir: dir, chrome: chrome, timeout: pdfTimeout}
}

// Entry is one report of the list. HTML and PDF are file names in the
// folder; PDF is empty when it was not created.
type Entry struct {
	Title     string    `json:"title"`
	Question  string    `json:"question"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	HTML      string    `json:"html"`
	PDF       string    `json:"pdf"`
	PDFError  string    `json:"pdf_error"`
}

// Prepare creates the folder if needed and checks that it is writable, so
// that a run does not spend quota for a report that cannot be saved.
func (s *Store) Prepare() error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	s.removeLeftovers()
	f, err := os.CreateTemp(s.dir, tempPrefix)
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// removeLeftovers deletes the temporary files of an app that was killed
// while saving: they may hold report data and are never listed.
func (s *Store) removeLeftovers() {
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, f := range files {
		info, err := f.Info()
		if err == nil && f.Type().IsRegular() && strings.HasPrefix(f.Name(), tempPrefix) && time.Since(info.ModTime()) > leftoverAge {
			_ = os.Remove(filepath.Join(s.dir, f.Name()))
		}
	}
}

const (
	tempPrefix  = ".tmp-fudo-"
	leftoverAge = time.Hour // far above the time of a save
)

// Save writes the files of one report. The HTML file is written first and
// kept whatever happens to the PDF. The trace comes last: a report is listed
// once all its files are there. content is nil for a run without an answer.
func (s *Store) Save(ctx context.Context, t Trace, content *Content) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Entry{}, err
	}
	base, err := s.freeName(t.EndedAt.Format("2006-01-02_1504") + "_" + slug(t.Title))
	if err != nil {
		return Entry{}, err
	}
	html := filepath.Join(s.dir, base+".html")
	if err := s.write(html, func(f *os.File) error { return WriteHTML(f, t, content) }); err != nil {
		return Entry{}, err
	}

	pdf := filepath.Join(s.dir, base+".pdf")
	t.PDF = PDFStatus{Created: true}
	if err := s.print(ctx, html, pdf); err != nil {
		t.PDF = PDFStatus{Error: err.Error()}
	}

	err = s.write(filepath.Join(s.dir, base+".json"), func(f *os.File) error {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(t)
	})
	if err != nil {
		// Without its trace the report would stay on disk but never be listed.
		_ = os.Remove(html)
		_ = os.Remove(pdf)
		return Entry{}, err
	}
	return entry(base, t), nil
}

func entry(base string, t Trace) Entry {
	e := Entry{Title: t.Title, Question: t.Question, Status: t.Status, CreatedAt: t.EndedAt, HTML: base + ".html", PDFError: t.PDF.Error}
	if t.PDF.Created {
		e.PDF = base + ".pdf"
	}
	return e
}

// freeName returns name, or name-2, name-3… when files already use it.
func (s *Store) freeName(name string) (string, error) {
	for i := 1; i < 1000; i++ {
		base := name
		if i > 1 {
			base = fmt.Sprintf("%s-%d", name, i)
		}
		used := false
		for _, ext := range []string{".html", ".pdf", ".json"} {
			if _, err := os.Lstat(filepath.Join(s.dir, base+ext)); !errors.Is(err, os.ErrNotExist) {
				used = true
			}
		}
		if !used {
			return base, nil
		}
	}
	return "", errors.New("no free report name")
}

// write fills a private temporary file, then gives it its final name.
func (s *Store) write(path string, fill func(*os.File) error) error {
	f, err := os.CreateTemp(s.dir, tempPrefix) // mode 600
	if err != nil {
		return err
	}
	if err := errors.Join(fill(f), f.Sync(), f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) print(ctx context.Context, html, pdf string) error {
	// Chrome writes into a file that already exists with mode 600.
	f, err := os.CreateTemp(s.dir, tempPrefix+"*.pdf")
	if err != nil {
		return errors.New("fichier PDF impossible à créer")
	}
	_ = f.Close()
	defer func() { _ = os.Remove(f.Name()) }() // no effect once renamed
	if err := printPDF(ctx, s.chrome, html, f.Name(), s.timeout); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(f.Name(), 0o600), os.Rename(f.Name(), pdf)); err != nil {
		return errors.New("fichier PDF impossible à enregistrer")
	}
	return nil
}

const maxTraceSize = 16 << 20

// List returns the reports of the folder, newest first. Other files and
// unreadable traces are ignored.
func (s *Store) List() ([]Entry, error) {
	files, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, f := range files {
		present[f.Name()] = f.Type().IsRegular()
	}
	var out []Entry
	for _, f := range files {
		base, isTrace := strings.CutSuffix(f.Name(), ".json")
		if !isTrace || !present[f.Name()] || !present[base+".html"] {
			continue
		}
		if info, err := f.Info(); err != nil || info.Size() > maxTraceSize {
			continue
		}
		t, err := readTrace(filepath.Join(s.dir, f.Name()))
		if err != nil || t.Title == "" || t.EndedAt.IsZero() {
			continue
		}
		t.PDF.Created = present[base+".pdf"]
		out = append(out, entry(base, t))
	}
	slices.SortStableFunc(out, func(a, b Entry) int {
		// In the same minute, name-2 is newer than name.
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(len(b.HTML), len(a.HTML)), cmp.Compare(b.HTML, a.HTML))
	})
	return out, nil
}

// ErrUnreadable means that the content of a listed report is damaged.
var ErrUnreadable = errors.New("report: unreadable content")

// Read returns a report of the list, prepared from its trace. name is the HTML
// file name; as in Open, it is only compared with the list.
func (s *Store) Read(name string) (Entry, View, error) {
	entries, err := s.List()
	if err != nil {
		return Entry{}, View{}, err
	}
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.HTML == name })
	if i < 0 {
		return Entry{}, View{}, os.ErrNotExist
	}
	e := entries[i]
	t, err := readTrace(filepath.Join(s.dir, strings.TrimSuffix(e.HTML, ".html")+".json"))
	if err != nil {
		return e, View{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if len(t.Content) == 0 || string(t.Content) == "null" {
		if t.Status != StatusPartial {
			return e, View{}, fmt.Errorf("%w: no content in a complete report", ErrUnreadable)
		}
		return e, NewView(t, nil), nil // the run ended without an answer
	}
	content, err := ParseContent(t.Content)
	if err != nil {
		return e, View{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	return e, NewView(t, content), nil
}

func readTrace(path string) (Trace, error) {
	var t Trace
	data, err := os.ReadFile(path)
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(data, &t)
}

// Open opens a file of the list. name is only compared with the list: it is
// never used as a path.
func (s *Store) Open(name string) (*os.File, error) {
	entries, err := s.List()
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		for _, file := range []string{e.HTML, e.PDF} {
			if file != "" && file == name {
				return os.Open(filepath.Join(s.dir, file))
			}
		}
	}
	return nil, os.ErrNotExist
}

var (
	accents = strings.NewReplacer(
		"à", "a", "á", "a", "â", "a", "ä", "a", "ã", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
		"í", "i", "î", "i", "ï", "i", "ì", "i", "ñ", "n", "ó", "o", "ô", "o", "ö", "o", "ò", "o",
		"ú", "u", "ù", "u", "û", "u", "ü", "u", "œ", "oe", "æ", "ae")
	notSlug = regexp.MustCompile(`[^a-z0-9]+`)
)

const maxSlug = 60

// slug turns a title into a part of a file name.
func slug(title string) string {
	s := notSlug.ReplaceAllString(accents.Replace(strings.ToLower(title)), "-")
	s = strings.Trim(s[:min(len(s), maxSlug)], "-")
	if s == "" {
		return "rapport"
	}
	return s
}
