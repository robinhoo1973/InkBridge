package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestBookInfoCacheRoundTrip(t *testing.T) {
	app, _, _ := newTestApp(t)
	book := &model.Book{BookID: "b1", Title: "测试"}
	path, err := app.bookInfoPath(book.BookID)
	if err != nil {
		t.Fatal(err)
	}
	info := &model.BookInfo{
		BookID: "b1", Title: "测试", Intro: "简介", Rating: 88.5,
		RatingCount: 12, FetchedAt: time.Now().Unix(),
	}
	if err := writeBookInfoCache(path, info); err != nil {
		t.Fatal(err)
	}
	got, err := app.CachedBookInfo(book)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Intro != "简介" || got.Rating != 88.5 || got.RatingCount != 12 {
		t.Fatalf("cached info = %#v", got)
	}
	if !BookInfoFresh(got, time.Now()) {
		t.Fatal("fresh cache not recognized")
	}
	if BookInfoFresh(got, time.Now().Add(BookInfoTTL+time.Hour)) {
		t.Fatal("expired cache recognized as fresh")
	}
}

func TestBookInfoCacheMissingAndCorrupt(t *testing.T) {
	app, _, _ := newTestApp(t)
	book := &model.Book{BookID: "b1"}
	got, err := app.CachedBookInfo(book)
	if err != nil || got != nil {
		t.Fatalf("missing cache = %#v, %v", got, err)
	}
	path, err := app.bookInfoPath(book.BookID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CachedBookInfo(book); err == nil {
		t.Fatal("corrupt cache did not report an error")
	}
}

func TestRefreshBookInfoNeedsSession(t *testing.T) {
	app, _, _ := newTestApp(t)
	if _, err := app.RefreshBookInfo(context.Background(), &model.Book{BookID: "b1"}); err == nil {
		t.Fatal("refresh without a session did not fail")
	}
}
