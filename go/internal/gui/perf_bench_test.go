package gui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2/test"

	"github.com/robinhoo1973/InkBridge/go/internal/config"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/service"
)

func newBenchUI(b *testing.B) *ui {
	b.Helper()
	dir := b.TempDir()
	root := filepath.Join(dir, "kindle")
	if err := os.MkdirAll(filepath.Join(root, "documents"), 0o755); err != nil {
		b.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	paths := config.Paths{
		StateDir: stateDir, StageDir: filepath.Join(stateDir, "azw3"),
		NotesDir: filepath.Join(stateDir, "notes"), StateFile: filepath.Join(stateDir, "state.json"),
		Ledger: filepath.Join(stateDir, "ledger.json"),
	}
	svc := service.Adopt(root, paths, map[string]any{"books": map[string]any{}}, map[string]any{"annotations": map[string]any{}}, "", nil)
	// Adopt opens the SQLite cache; release it before TempDir cleanup
	// (Windows cannot remove files that still have open handles).
	b.Cleanup(svc.Close)
	a := test.NewApp()
	b.Cleanup(a.Quit)
	u := newUI(a, a.NewWindow("bench"), svc)
	b.Cleanup(func() {
		if u.detail != nil {
			u.detail.gen.Add(1)
			u.detail.wg.Wait()
		}
	})
	return u
}

func benchCatalog(u *ui, n int) []*model.Book {
	books := make([]*model.Book, n)
	for i := range books {
		b := &model.Book{BookID: fmt.Sprintf("book-%03d", i), Title: fmt.Sprintf("三体 第%d部", i), Author: "刘慈欣"}
		books[i] = b
		// Simulate a typical 600x900 cover retained at full resolution.
		u.coverCache[b.BookID+"\x00"+b.CoverURL] = image.NewNRGBA(image.Rect(0, 0, 600, 900))
	}
	return books
}

func BenchmarkCatalogRebuild35(b *testing.B) {
	u := newBenchUI(b)
	u.catalog = benchCatalog(u, 35)
	u.renderCatalog() // warm cards/widgets; measure steady-state filtering
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		u.renderCatalog()
	}
}

func BenchmarkDetailPublic500(b *testing.B) {
	u := newBenchUI(b)
	p := u.detail
	p.book = &model.Book{BookID: "b1", Title: "三体"}
	p.cacheLoaded = true
	for i := 0; i < 500; i++ {
		p.public = append(p.public, model.Annotation{Key: fmt.Sprintf("k%d", i), Text: "热门划线内容，用于测量详情页构建成本。", Note: "书友想法内容", Author: "读者", ChapterTitle: "第一章", Likes: 3, Users: 5, Kind: "bestbookmark"})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.renderPublic()
	}
}

func BenchmarkCatalogRefresh35(b *testing.B) {
	u := newBenchUI(b)
	u.catalog = benchCatalog(u, 35)
	u.renderCatalog()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fresh := make([]*model.Book, len(u.catalog))
		for j, old := range u.catalog {
			cp := *old
			fresh[j] = &cp
		}
		u.catalog = fresh
		u.renderCatalog()
	}
}

func BenchmarkToggleTheme35(b *testing.B) {
	u := newBenchUI(b)
	u.catalog = benchCatalog(u, 35)
	u.renderCatalog()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		u.toggleTheme()
	}
}
