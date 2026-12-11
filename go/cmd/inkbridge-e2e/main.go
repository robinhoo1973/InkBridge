//go:build e2e

// Command inkbridge-e2e is a non-shipped service-level test harness. It must
// not import internal/gui, so it stays CGO-free and cross-compilable.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
	"github.com/robinhoo1973/InkBridge/go/internal/version"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

type result struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Actual   string   `json:"actual"`
	Reason   string   `json:"reason,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
}

type fakeWeRead struct {
	mu            sync.Mutex
	bookmarks     []map[string]any
	reviews       []map[string]any
	publicReviews []map[string]any
	bestBookmarks []map[string]any
	chapters      []map[string]any
}

func newFakeWeRead() *fakeWeRead {
	return &fakeWeRead{
		chapters: []map[string]any{{"chapterUid": 1, "title": "第一章"}},
		bookmarks: []map[string]any{
			{
				"bookmarkId": "bm-1", "chapterUid": 1, "range": "1-3",
				"markText": "自动化测试划线", "createTime": 1,
			},
			{
				"bookmarkId": "bm-2", "chapterUid": 1, "range": "4-6",
				"markText": "第二条划线", "createTime": 3,
			},
		},
		reviews: []map[string]any{
			{
				"reviewId": "rv-1", "chapterUid": 1, "range": "1-3",
				"abstract": "自动化测试划线", "content": "初始想法",
				"chapterName": "第一章", "createTime": 2,
			},
			{
				"reviewId": "rv-2", "chapterUid": 1, "range": "4-6",
				"abstract": "第二条划线", "content": "第二条想法",
				"chapterName": "第一章", "createTime": 4,
			},
		},
	}
}

func (f *fakeWeRead) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/web/book/bookmarklist":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"chapters": f.chapters, "updated": f.bookmarks,
		})
	case r.URL.Path == "/web/review/list":
		if r.URL.Query().Get("mine") == "1" {
			rows := make([]any, 0, len(f.reviews))
			for _, review := range f.reviews {
				rows = append(rows, map[string]any{"review": review})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"reviews": rows})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"reviews": f.publicReviews})
	case r.URL.Path == "/web/book/bestbookmarks":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bestBookMarks": map[string]any{"chapters": f.chapters, "items": f.bestBookmarks},
		})
	case strings.HasPrefix(r.URL.Path, "/web/reader/"):
		_, _ = w.Write([]byte(`{"psvts":"e2e-psvts","pclts":"0","token":"e2e-token"}`))
	case r.URL.Path == "/web/book/chapterInfos":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []any{map[string]any{"updated": []any{map[string]any{
				"chapterUid": 1, "title": "第一章", "wordCount": 100,
			}}}},
		})
	case strings.HasPrefix(r.URL.Path, "/web/book/chapter/"):
		_, _ = w.Write([]byte(fakeShard()))
	case r.URL.Path == "/web/shelf/sync":
		_ = json.NewEncoder(w).Encode(map[string]any{"books": []any{}})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeWeRead) setReviewContent(content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, review := range f.reviews {
		review["content"] = content
	}
}

func (f *fakeWeRead) session(server *httptest.Server) *weread.Session {
	s := &weread.Session{
		BaseURL: server.URL,
		Cookies: map[string]string{"wr_skey": "e2e"},
		Tokens:  &weread.Tokens{VID: "e2e-account"},
	}
	s.SetHTTPClient(server.Client())
	return s
}

func tempPaths(root string) config.Paths {
	stateDir := filepath.Join(root, "state")
	return config.Paths{
		Home:      root,
		StateDir:  stateDir,
		StageDir:  filepath.Join(stateDir, "azw3"),
		NotesDir:  filepath.Join(stateDir, "notes"),
		StateFile: filepath.Join(stateDir, "state.json"),
		Ledger:    filepath.Join(stateDir, "ledger.json"),
	}
}

var keepTemp bool

func newHarness() (string, *service.App, *fakeWeRead, func(), error) {
	root, err := os.MkdirTemp("", "inkbridge-e2e-*")
	if err != nil {
		return "", nil, nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(root) }
	if err := os.MkdirAll(filepath.Join(root, "kindle", "documents"), 0o755); err != nil {
		cleanup()
		return "", nil, nil, nil, err
	}
	fake := newFakeWeRead()
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	paths := tempPaths(root)
	app := service.Adopt(filepath.Join(root, "kindle"), paths,
		map[string]any{"books": map[string]any{}},
		map[string]any{"annotations": map[string]any{}},
		"", fake.session(server))
	closeFn := func() {
		app.Close()
		server.Close()
		if !keepTemp {
			cleanup()
		}
	}
	return root, app, fake, closeFn, nil
}

func e2eBook() *model.Book {
	return &model.Book{BookID: "e2e-book", Title: "E2E Book", Author: "E2E", Format: "epub"}
}

func fakeShard() string {
	body := "x" + strings.Repeat("A", 32)
	return weread.MD5Hex(body) + body
}

func scenarioSmoke() result {
	root, app, _, closeFn, err := newHarness()
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer closeFn()
	if err := app.SaveState(); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	return result{Status: "PASS", Actual: fmt.Sprintf("service harness ready at %s", root)}
}

func scenarioNotesPull() result {
	root, app, _, closeFn, err := newHarness()
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer closeFn()
	book := e2eBook()
	anns, err := app.PullNotes(context.Background(), book)
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	cached, err := app.CachedNotes(book)
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	evidence := evidencePaths(filepath.Join(root, "state", "annotations", book.BookID+".json"))
	if len(anns) < 2 || len(cached) != len(anns) {
		return result{Status: "FAIL", Actual: fmt.Sprintf("annotations=%d cached=%d", len(anns), len(cached)), Evidence: evidence}
	}
	return result{Status: "PASS", Actual: fmt.Sprintf("annotations=%d cached=%d", len(anns), len(cached)), Evidence: evidence}
}

func scenarioNotesIdempotent() result {
	root, app, _, closeFn, err := newHarness()
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer closeFn()
	book := e2eBook()
	first, err := app.PullNotes(context.Background(), book)
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	second, err := app.PullNotes(context.Background(), book)
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	one := annotationKeys(first)
	two := annotationKeys(second)
	evidence := evidencePaths(filepath.Join(root, "state", "annotations", book.BookID+".json"))
	if !slices.Equal(one, two) {
		return result{Status: "FAIL", Actual: fmt.Sprintf("first=%v second=%v", one, two), Evidence: evidence}
	}
	return result{Status: "PASS", Actual: "keys stable: " + strings.Join(one, ","), Evidence: evidence}
}

func scenarioNotesMutation() result {
	root, app, fake, closeFn, err := newHarness()
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer closeFn()
	book := e2eBook()
	if _, err := app.PullNotes(context.Background(), book); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	fake.setReviewContent("修改后的想法")
	anns, err := app.PullNotes(context.Background(), book)
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	evidence := evidencePaths(filepath.Join(root, "state", "annotations", book.BookID+".json"))
	for _, ann := range anns {
		if ann.Note == "修改后的想法" {
			return result{Status: "PASS", Actual: "mutation observed", Evidence: evidence}
		}
	}
	return result{Status: "FAIL", Actual: "updated review not found", Evidence: evidence}
}

func scenarioNotesTombstone() result {
	root, app, _, closeFn, err := newHarness()
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer closeFn()
	book := e2eBook()
	anns, err := app.PullNotes(context.Background(), book)
	if err != nil || len(anns) == 0 {
		return result{Status: "FAIL", Reason: fmt.Sprintf("initial pull: %v", err)}
	}
	key := anns[0].Key
	if err := app.DeleteLocalNote(book.BookID, key, false); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	after, err := app.PullNotes(context.Background(), book)
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	evidence := evidencePaths(filepath.Join(root, "state", "annotations", book.BookID+".json"))
	for _, ann := range after {
		if ann.Key == key {
			return result{Status: "FAIL", Actual: "tombstoned note resurrected", Evidence: evidence}
		}
	}
	return result{Status: "PASS", Actual: "tombstone held", Evidence: evidence}
}

func scenarioDownload() result {
	root, app, _, closeFn, err := newHarness()
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer closeFn()
	book := e2eBook()
	if _, err := app.Download(context.Background(), book, nil); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	info, err := os.Stat(book.EPUBPath)
	if err != nil || info.Size() <= 0 {
		return result{Status: "FAIL", Reason: fmt.Sprintf("epub: %v", err)}
	}
	return result{Status: "PASS", Actual: "annotated EPUB built", Evidence: evidencePaths(book.EPUBPath, filepath.Join(root, "state", "annotations", book.BookID+".json"))}
}

func scenarioConvertWrite() result {
	root, err := os.MkdirTemp("", "inkbridge-e2e-convert-*")
	if err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	defer func() {
		if !keepTemp {
			_ = os.RemoveAll(root)
		}
	}()
	epubPath := filepath.Join(root, "book.epub")
	if err := writeMinimalEPUB(epubPath); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	bag := filepath.Join(root, "kindle")
	if err := os.MkdirAll(filepath.Join(bag, "documents"), 0o755); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	b := &model.Book{
		BookID: "e2e-convert", Title: "E2E Convert", Author: "E2E",
		EPUBPath: epubPath, Staged: filepath.Join(root, "book.azw3"), Status: "待转换",
	}
	if err := convert.ConvertBook(context.Background(), b); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	if err := convert.CopyBookToShelf(b, bag); err != nil {
		return result{Status: "FAIL", Reason: err.Error()}
	}
	info, err := os.Stat(b.Shelf)
	if err != nil || info.Size() <= 0 {
		return result{Status: "FAIL", Reason: fmt.Sprintf("shelf file: %v", err)}
	}
	return result{Status: "PASS", Actual: "azw3 written to Kindle shelf", Evidence: evidencePaths(b.Shelf)}
}

func writeMinimalEPUB(path string) error {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(content))
		return err
	}
	const opf = `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="uid">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:identifier id="uid">e2e-convert</dc:identifier>
    <dc:title>E2E Convert</dc:title>
    <dc:creator>E2E</dc:creator>
    <dc:language>zh-CN</dc:language>
  </metadata>
  <manifest><item id="ch1" href="ch1.xhtml" media-type="application/xhtml+xml"/></manifest>
  <spine><itemref idref="ch1"/></spine>
</package>`
	if err := add("mimetype", "application/epub+zip"); err != nil {
		return err
	}
	if err := add("META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="EPUB/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`); err != nil {
		return err
	}
	if err := add("EPUB/content.opf", opf); err != nil {
		return err
	}
	if err := add("EPUB/ch1.xhtml", `<html><head><title>c1</title></head><body><p>测试内容</p></body></html>`); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func scenarioUploadBlocked() result {
	return result{Status: "BLOCKED",
		Reason: "upload and QR-login completion have no injectable base URL in the current production seam; use a live account"}
}

func evidencePaths(paths ...string) []string {
	if !keepTemp {
		return nil
	}
	return paths
}

func annotationKeys(anns []model.Annotation) []string {
	out := make([]string, 0, len(anns))
	for _, ann := range anns {
		out = append(out, ann.Key)
	}
	sort.Strings(out)
	return out
}

var scenarios = map[string]func() result{
	"smoke":            scenarioSmoke,
	"notes-pull":       scenarioNotesPull,
	"notes-idempotent": scenarioNotesIdempotent,
	"notes-mutation":   scenarioNotesMutation,
	"notes-tombstone":  scenarioNotesTombstone,
	"download":         scenarioDownload,
	"convert-write":    scenarioConvertWrite,
	"upload":           scenarioUploadBlocked,
}

func main() {
	var scenario, jsonOut string
	var list, keep bool
	flag.StringVar(&scenario, "scenario", "smoke", "scenario name")
	flag.StringVar(&jsonOut, "json-out", "", "write JSON results to this path")
	flag.BoolVar(&list, "list", false, "list scenario names")
	flag.BoolVar(&keep, "keep", false, "keep temporary state (diagnostics only)")
	flag.Parse()
	keepTemp = keep
	if list {
		names := make([]string, 0, len(scenarios))
		for name := range scenarios {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Println(name)
		}
		return
	}
	run, ok := scenarios[scenario]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown scenario %q; use --list\n", scenario)
		os.Exit(2)
	}
	res := run()
	if res.Name == "" {
		res.Name = scenario
	}
	fmt.Printf("E2E_STEP %s %s %s\n", res.Name, res.Status, res.Actual)
	if res.Reason != "" {
		fmt.Printf("E2E_REASON %s %s\n", res.Name, res.Reason)
	}
	if jsonOut != "" {
		_ = os.MkdirAll(filepath.Dir(jsonOut), 0o755)
		doc := map[string]any{"version": version.String(), "results": []result{res}}
		if err := writeJSON(jsonOut, doc); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if res.Status != "PASS" {
		os.Exit(1)
	}
}

func writeJSON(path string, doc any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".e2e-json-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if err := json.NewEncoder(f).Encode(doc); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
