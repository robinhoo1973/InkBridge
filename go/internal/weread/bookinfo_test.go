package weread

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchBookInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/web/book/info" || r.URL.Query().Get("bookId") != "42" {
			t.Errorf("request = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{
			"bookId":42,"title":"测试书","author":"作者","translator":"译者",
			"intro":"<p>第一段 &amp; 说明</p><p>第二段</p>",
			"category":"文学","publisher":"某出版社","publishTime":"2020-01-01",
			"isbn":"9780000000000","wordCount":123000,
			"newRating":797,"newRatingCount":456
		}`))
	}))
	defer srv.Close()
	s := &Session{Cookies: map[string]string{"wr_skey": "x"}, client: srv.Client(), BaseURL: srv.URL}
	info, err := FetchBookInfo(s, "42")
	if err != nil {
		t.Fatal(err)
	}
	if info.BookID != "42" || info.Title != "测试书" || info.Author != "作者" ||
		info.Translator != "译者" || info.Category != "文学" || info.WordCount != 123000 {
		t.Fatalf("info = %#v", info)
	}
	if info.Intro != "第一段 & 说明\n第二段" {
		t.Fatalf("intro = %q", info.Intro)
	}
	if info.Rating != 79.7 || info.RatingCount != 456 {
		t.Fatalf("rating = %v count=%d", info.Rating, info.RatingCount)
	}
}

func TestFetchBookInfoAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errCode":-2041,"errMsg":"接口不可用"}`))
	}))
	defer srv.Close()
	s := &Session{Cookies: map[string]string{"wr_skey": "x"}, client: srv.Client(), BaseURL: srv.URL}
	_, err := FetchBookInfo(s, "42")
	if err == nil || !strings.Contains(err.Error(), "接口不可用") {
		t.Fatalf("err = %v", err)
	}
}

func TestCleanBookIntro(t *testing.T) {
	got := cleanBookIntro("  <div>甲<br>乙</div><p>丙&nbsp;丁</p>  ")
	if got != "甲\n乙\n丙 丁" {
		t.Fatalf("clean intro = %q", got)
	}
}
