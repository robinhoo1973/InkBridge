package weread

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublicNotesAPI(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/web/book/bestbookmarks", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("bookId") != "b1" {
			t.Errorf("bookId = %q", r.URL.Query().Get("bookId"))
		}
		_, _ = w.Write([]byte(`{"bestBookMarks":{"totalCount":1,"chapters":[{"chapterUid":1,"title":"第一章"}],"items":[
			{"bookmarkId":"bm1","chapterUid":1,"range":"10-20","markText":"热门划线","totalCount":42}
		]}}`))
	})
	mux.HandleFunc("/web/review/list", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("mine") != "0" {
			t.Errorf("mine = %q", q.Get("mine"))
		}
		if q.Get("listType") == "2" {
			_, _ = w.Write([]byte(`{"totalCount":1,"reviews":[{"likesCount":7,"reviewId":"rv1","review":{
				"reviewId":"rv1","chapterUid":1,"chapterTitle":"第一章","range":"10-20",
				"abstract":"划线","content":"书友书评","createTime":1700000000,"star":80,
				"author":{"name":"张三","userVid":123}
			}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"totalCount":0,"reviews":[]}`))
	})
	mux.HandleFunc("/web/book/readreviews", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("body: %v", err)
		}
		if req["bookId"] != "b1" {
			t.Errorf("bookId = %#v", req["bookId"])
		}
		if rows, ok := req["reviews"].([]any); !ok || len(rows) != 1 {
			t.Errorf("reviews = %#v", req["reviews"])
		}
		_, _ = w.Write([]byte(`{"bookId":"b1","chapterUid":1,"reviews":[{"range":"10-20","pageReviews":[
			{"reviewId":"th1","review":{"reviewId":"th1","chapterUid":1,"chapterTitle":"第一章","range":"10-20",
			"abstract":"划线","content":"书友想法","author":{"name":"李四","userVid":456}}}
		]}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	s := &Session{
		Cookies: map[string]string{"wr_skey": "x", "wr_vid": "999"},
		client:  srv.Client(),
		BaseURL: srv.URL,
	}
	marks, chapters, err := s.BestBookmarks("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0].MarkText != "热门划线" || marks[0].TotalCount != 42 {
		t.Fatalf("marks = %#v", marks)
	}
	if chapters[1] != "第一章" {
		t.Fatalf("chapters = %#v", chapters)
	}
	reviews, err := s.PublicReviews("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 || reviews[0].Author != "张三" || reviews[0].Likes != 7 || reviews[0].Self {
		t.Fatalf("reviews = %#v", reviews)
	}
	thoughts, err := s.ReadReviews("b1", marks)
	if err != nil {
		t.Fatal(err)
	}
	if len(thoughts) != 1 || thoughts[0].Author != "李四" || thoughts[0].Content != "书友想法" {
		t.Fatalf("thoughts = %#v", thoughts)
	}
}
