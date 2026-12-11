package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

type progressFake struct {
	mu        sync.Mutex
	current   weread.CloudProgress
	target    *weread.CloudProgress
	posts     int
	writeOK   bool
	readback  bool
	readError bool
}

func (p *progressFake) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/web/reader/"):
		_, _ = w.Write([]byte(`<script>window.__STATE__={"token":"tok","psvts":"ps-1","pclts":1700000000}</script>`))
	case r.URL.Path == "/web/book/chapterInfos":
		_, _ = w.Write([]byte(`{"data":[{"updated":[{"chapterUid":1,"title":"第一章"},{"chapterUid":2,"title":"第二章"}]}]}`))
	case r.URL.Path == "/web/book/getProgress" && r.Method == http.MethodGet:
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.readError {
			http.Error(w, "progress unavailable", http.StatusInternalServerError)
			return
		}
		if !p.readback {
			http.Error(w, "progress unavailable", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"bookId":"local1","progress":%d,"chapterUid":%d,"chapterOffset":%d,"chapterIdx":0}`,
			p.current.Progress, p.current.ChapterUID, p.current.ChapterOffset)
	case r.URL.Path == "/web/book/read":
		p.mu.Lock()
		defer p.mu.Unlock()
		p.posts++
		if p.writeOK {
			p.readback = true
			if p.target != nil {
				p.current = *p.target
			}
		}
		_, _ = w.Write([]byte(`{}`))
	case r.URL.Path == "/web/shelf/sync":
		http.Error(w, "shelf unavailable", http.StatusInternalServerError)
	default:
		http.NotFound(w, r)
	}
}

func newProgressPushFixture(t *testing.T) (*App, *model.Book, *progressFake) {
	t.Helper()
	app, book, _, _ := localProgressTestFixture(t)
	fake := &progressFake{writeOK: true, readback: true}
	srv := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(srv.Close)
	s := &weread.Session{
		Cookies: map[string]string{"wr_skey": "test"},
		BaseURL: srv.URL,
	}
	s.SetHTTPClient(srv.Client())
	app.Session = s
	return app, book, fake
}

func TestPushKindleProgressRequiresConfirmation(t *testing.T) {
	app, book, fake := newProgressPushFixture(t)
	_, err := app.PushKindleProgress(context.Background(), book, false)
	if !errors.Is(err, weread.ErrProgressWriteConfirmationRequired) {
		t.Fatalf("err = %v, want confirmation required", err)
	}
	if fake.posts != 0 {
		t.Fatalf("unconfirmed push wrote %d times", fake.posts)
	}
}

func TestPushKindleProgressWritesOnceAndReadsBack(t *testing.T) {
	app, book, fake := newProgressPushFixture(t)
	plan, err := app.KindleProgressPlan(context.Background(), book)
	if err != nil {
		t.Fatal(err)
	}
	fake.current = weread.CloudProgress{Progress: 1, ChapterUID: plan.Target.ChapterUID, ChapterOffset: 1}
	fake.target = &plan.Target
	fake.readback = true
	got, err := app.PushKindleProgress(context.Background(), book, true)
	if err != nil {
		t.Fatal(err)
	}
	if fake.posts != 1 {
		t.Fatalf("writes = %d, want 1", fake.posts)
	}
	if got.Current == nil || got.Current.ChapterUID != plan.Target.ChapterUID {
		t.Fatalf("readback = %#v", got.Current)
	}
}

func TestPushKindleProgressNoWriteWhenAlreadyThere(t *testing.T) {
	app, book, fake := newProgressPushFixture(t)
	plan, err := app.KindleProgressPlan(context.Background(), book)
	if err != nil {
		t.Fatal(err)
	}
	fake.current = plan.Target
	_, err = app.PushKindleProgress(context.Background(), book, true)
	if err == nil || !strings.Contains(err.Error(), "无需写入") {
		t.Fatalf("err = %v, want no-op", err)
	}
	if fake.posts != 0 {
		t.Fatalf("no-op wrote %d times", fake.posts)
	}
}

func TestPushKindleProgressReadbackMismatchNoRetry(t *testing.T) {
	app, book, fake := newProgressPushFixture(t)
	fake.writeOK = false
	fake.readback = true
	fake.current = weread.CloudProgress{Progress: 1, ChapterUID: 1, ChapterOffset: 1}
	_, err := app.PushKindleProgress(context.Background(), book, true)
	if err == nil || !strings.Contains(err.Error(), "回读进度与写入不一致") {
		t.Fatalf("err = %v, want mismatch", err)
	}
	if fake.posts != 1 {
		t.Fatalf("writes = %d, want 1", fake.posts)
	}
}

func TestPushKindleProgressReadbackFailureNoRetry(t *testing.T) {
	app, book, fake := newProgressPushFixture(t)
	fake.writeOK = false
	fake.readError = true
	_, err := app.PushKindleProgress(context.Background(), book, true)
	if err == nil || !strings.Contains(err.Error(), "回读失败，未重试") {
		t.Fatalf("err = %v, want readback failure", err)
	}
	if fake.posts != 1 {
		t.Fatalf("writes = %d, want 1", fake.posts)
	}
}
