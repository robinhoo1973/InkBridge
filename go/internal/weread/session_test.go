package weread

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSwapPositions(t *testing.T) {
	cases := map[string][]int{
		"aGVsbG8=":         {0, 2},
		"aGVsbG8gd29ybGQ=": {1, 0, 1, 2, 7, 11, 5, 3},
		"QUJDREVGR0g=":     {1, 3, 3, 6, 6, 1, 1, 5, 5, 1},
		"MTIzNDU2Nzg5MA==": {1, 0, 1, 11, 1, 0, 1, 1},
	}
	for in, want := range cases {
		got := SwapPositions(in)
		if len(got) != len(want) {
			t.Fatalf("SwapPositions(%q) = %v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("SwapPositions(%q) = %v, want %v", in, got, want)
			}
		}
	}
}

func TestDecodeEncoded(t *testing.T) {
	got, err := DecodeEncoded("XaGVsbG8=")
	if err != nil {
		t.Fatal(err)
	}
	if want := "VƆlo"; got != want {
		t.Fatalf("DecodeEncoded = %q, want %q", got, want)
	}
	got, err = DecodeEncoded("XaGVsbG8gd29ybGQ=")
	if err != nil {
		t.Fatal(err)
	}
	want := "\x19" + strings.Repeat(string(rune(0xFFFD)), 5) + "oo`td"
	if got != want {
		t.Fatalf("DecodeEncoded = %q, want %q", got, want)
	}
}

func TestCheckedBodyAndShards(t *testing.T) {
	body := `{"text":"hello"}`
	shard := strings.ToUpper(MD5Hex(body)) + body
	got, err := CheckedBody(shard)
	if err != nil || got != body {
		t.Fatalf("CheckedBody = %q, %v", got, err)
	}
	if _, err := CheckedBody(shard[:20]); err == nil {
		t.Fatal("short non-empty shard must be an error")
	}
	if got, err := CheckedBody(MD5Hex("")); err != nil || got != "" {
		t.Fatalf("empty-MD5 shard = %q, %v", got, err)
	}
	if got, err := CheckedBody(""); err != nil || got != "" {
		t.Fatalf("optional empty shard = %q, %v", got, err)
	}
	if _, err := CheckedBody(strings.Repeat("0", 32) + body); err == nil {
		t.Fatal("expected MD5 mismatch")
	}
}

func TestSessionHTTP(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/web/login/session/init", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("init method = %s", r.Method)
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload["vid"] != "v1" || payload["skey"] != "a1" {
			t.Errorf("init payload = %#v", payload)
		}
		http.SetCookie(w, &http.Cookie{Name: "wr_skey", Value: "skey-1", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "wr_vid", Value: "v1", Path: "/"})
		_, _ = w.Write([]byte(`{"success":1}`))
	})
	mux.HandleFunc("/web/book/chapterInfos", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") == "" {
			t.Error("missing Cookie header")
		}
		_, _ = w.Write([]byte(`{"data":[{"updated":[{"chapterUid":1,"wordCount":10,"title":"Ch"}]}]}`))
	})
	mux.HandleFunc("/web/book/chapter/e_0", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("shard method = %s", r.Method)
		}
		_, _ = w.Write([]byte(`"chapter-text"`))
	})
	mux.HandleFunc("/web/shelf/sync", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"books":[{"bookId":"b1","title":"书名","author":"作者","format":"epub"}],"bookProgress":[{"bookId":"b1","progress":42,"updateTime":1700000000}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	s := &Session{
		Cookies: map[string]string{"wr_skey": "old"},
		Tokens:  &Tokens{VID: "v1", AccessToken: "a1", RefreshToken: "r1"},
		client:  srv.Client(),
		BaseURL: srv.URL,
	}
	if err := s.InitWebCookies(); err != nil {
		t.Fatal(err)
	}
	if s.Cookies["wr_skey"] != "skey-1" {
		t.Fatalf("cookies = %#v", s.Cookies)
	}
	chapters, err := s.Chapters("b1")
	if err != nil || len(chapters) != 1 || chapters[0]["title"] != "Ch" {
		t.Fatalf("chapters = %#v, %v", chapters, err)
	}
	text, err := s.Shard("b1", 1, "ps", "e_0", false)
	if err != nil || text != "chapter-text" {
		t.Fatalf("shard = %q, %v", text, err)
	}
	books, err := s.Shelf()
	if err != nil || len(books) != 1 {
		t.Fatalf("shelf = %#v, %v", books, err)
	}
	modelBooks, err := FetchShelfBooks(s)
	if err != nil || len(modelBooks) != 1 || modelBooks[0].Title != "书名" {
		t.Fatalf("fetch = %#v, %v", modelBooks, err)
	}
	if modelBooks[0].ReadingProgress != 42 || modelBooks[0].ReadingUpdated != 1700000000 {
		t.Fatalf("progress = %#v", modelBooks[0])
	}
}

func TestNormalizeAssetURL(t *testing.T) {
	cases := map[string]string{
		"https:/res.wereawvqq.com/a.jpg":  "https://res.weread.qq.com/a.jpg",
		"https://res.wereawvqq.com/a.jpg": "https://res.weread.qq.com/a.jpg",
		"http:/res.weread.qq.com/a.jpg":   "http://res.weread.qq.com/a.jpg",
		"https://example.com/a.jpg":       "https://example.com/a.jpg",
	}
	for in, want := range cases {
		if got := normalizeAssetURL(in); got != want {
			t.Fatalf("normalizeAssetURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRawContextCancelsHTTPRequest(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	s := &Session{
		Cookies: map[string]string{},
		client:  &http.Client{},
		BaseURL: server.URL,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, _, err := s.RawContext(ctx, server.URL, nil, server.URL); err == nil {
		t.Fatal("canceled RawContext returned nil error")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("RawContext cancellation took %s", elapsed)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("server never saw the request")
	}
}
