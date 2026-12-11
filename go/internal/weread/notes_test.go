package weread

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNotesEndpointsRejectErrorPayloads(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"api-error", `{"errCode":-2041,"errMsg":"接口不可用"}`},
		{"non-object", `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/web/book/bookmarklist", func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			})
			mux.HandleFunc("/web/review/list", func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			s := &Session{
				Cookies: map[string]string{"wr_skey": "x"},
				client:  srv.Client(),
				BaseURL: srv.URL,
			}
			if _, err := s.Bookmarks("b1"); err == nil {
				t.Fatal("Bookmarks accepted an error payload as an empty list")
			}
			if _, err := s.Reviews("b1"); err == nil {
				t.Fatal("Reviews accepted an error payload as an empty list")
			}
		})
	}
}

func TestBookmarksAndReviews(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/web/book/bookmarklist", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") == "" {
			t.Error("missing cookie")
		}
		if r.URL.Query().Get("bookId") != "b1" {
			t.Errorf("bookId = %q", r.URL.Query().Get("bookId"))
		}
		_, _ = w.Write([]byte(`{"updated":[
			{"bookmarkId":"bm1","chapterUid":1,"range":"10-20","markText":"三代以上，人人皆知天文。","createTime":1700000000},
			{"bookmarkId":"bm2","chapterUid":2,"range":"3-8","markText":"七月流火。","createTime":1700000001}
		],"chapters":[{"chapterUid":1,"title":"第一章 天文"},{"chapterUid":2,"title":"第二章 历法"}]}`))
	})
	mux.HandleFunc("/web/review/list", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("listType") != "11" || q.Get("mine") != "1" {
			t.Errorf("review query = %s", r.URL.RawQuery)
		}
		if q.Get("maxIdx") != "0" {
			_, _ = w.Write([]byte(`{"reviews":[],"totalCount":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"totalCount":1,"reviews":[{"review":{
			"reviewId":"rv1","chapterUid":1,"chapterName":"第一章 天文","range":"10-20",
			"abstract":"三代以上，人人皆知天文。","content":"天文与统治合法性有关。","createTime":1700000002
		}}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	s := &Session{
		Cookies: map[string]string{"wr_skey": "x"},
		client:  srv.Client(),
		BaseURL: srv.URL,
	}
	bms, err := s.Bookmarks("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(bms) != 2 || bms[0].ChapterTitle != "第一章 天文" || bms[0].Range != "10-20" {
		t.Fatalf("bookmarks = %#v", bms)
	}
	reviews, err := s.Reviews("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 || reviews[0].ReviewID != "rv1" || reviews[0].Content == "" {
		t.Fatalf("reviews = %#v", reviews)
	}
}
