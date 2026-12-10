package weread

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newProgressTestSession(t *testing.T, srv *httptest.Server) *Session {
	t.Helper()
	return &Session{
		Cookies: map[string]string{"wr_skey": "test-skey"},
		client:  srv.Client(),
		BaseURL: srv.URL,
	}
}

func TestFetchShelfProgress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/web/shelf/sync" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{
			"books":[{"bookId":"b1"}],
			"bookProgress":[
				{"bookId":"b1","progress":42,"chapterUid":7,"chapterOffset":1234,
				 "chapterIdx":2,"updateTime":1700000000,"readingTime":3600},
				{"bookId":123,"progress":"100","chapterUid":"9","chapterOffset":"55",
				 "chapterIdx":"3","updateTime":"1700000001","readingTime":"60",
				 "finishTime":1700000002}
			]
		}`))
	}))
	defer srv.Close()
	s := newProgressTestSession(t, srv)

	got, err := FetchShelfProgress(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2: %#v", len(got), got)
	}
	b1 := got["b1"]
	if b1.Progress != 42 || b1.ChapterUID != 7 || b1.ChapterOffset != 1234 ||
		b1.ChapterIndex != 2 || b1.UpdateTime != 1700000000 ||
		b1.ReadingTime != 3600 || b1.Finished {
		t.Fatalf("b1 = %#v", b1)
	}
	numeric := got["123"]
	if numeric.Progress != 100 || numeric.ChapterUID != 9 ||
		numeric.ChapterOffset != 55 || numeric.ChapterIndex != 3 ||
		numeric.UpdateTime != 1700000001 || numeric.ReadingTime != 60 ||
		!numeric.Finished {
		t.Fatalf("123 = %#v", numeric)
	}
}

func TestReadingProgressWeb(t *testing.T) {
	cases := []struct {
		name string
		body string
		want CloudProgress
	}{
		{
			name: "direct",
			body: `{"bookId":"b1","progress":73,"chapterUid":12,"chapterOffset":3456,
				"chapterIdx":4,"updateTime":1700000000,"readingTime":1800}`,
			want: CloudProgress{
				Progress: 73, ChapterUID: 12, ChapterOffset: 3456,
				ChapterIndex: 4, UpdateTime: 1700000000, ReadingTime: 1800,
			},
		},
		{
			name: "gateway wrapper",
			body: `{"book":{"bookId":"b1","progress":64,"chapterUid":21,
				"chapterOffset":100,"chapterIdx":2,"updateTime":1700000001,
				"readingTime":600}}`,
			want: CloudProgress{
				Progress: 64, ChapterUID: 21, ChapterOffset: 100,
				ChapterIndex: 2, UpdateTime: 1700000001, ReadingTime: 600,
			},
		},
		{
			name: "field aliases",
			body: `{"readingProgress":57,"chapterId":8,"chapterPos":90,
				"chapterIndex":2,"updatedAt":1700000002,"recordReadingTime":120,
				"finishTime":1700000003}`,
			want: CloudProgress{
				Progress: 57, ChapterUID: 8, ChapterOffset: 90,
				ChapterIndex: 2, UpdateTime: 1700000002, ReadingTime: 120,
				Finished: true,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/web/book/getProgress" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				if r.Method != http.MethodGet {
					t.Errorf("method = %s", r.Method)
				}
				if r.URL.Query().Get("bookId") != "b1" {
					t.Errorf("bookId query = %q", r.URL.Query().Get("bookId"))
				}
				if r.URL.Query().Get("_") == "" {
					t.Error("missing cache-busting _ query")
				}
				if r.Header.Get("Cookie") == "" {
					t.Error("missing Cookie header")
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			s := newProgressTestSession(t, srv)

			got, err := s.ReadingProgress("b1")
			if err != nil {
				t.Fatal(err)
			}
			if *got != tc.want {
				t.Fatalf("progress = %#v, want %#v", *got, tc.want)
			}
		})
	}
}

func TestReadingProgressFallsBackToShelf(t *testing.T) {
	var webCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/book/getProgress":
			atomic.AddInt32(&webCalls, 1)
			http.Error(w, "web endpoint unavailable", http.StatusInternalServerError)
		case "/web/login/renewal":
			http.Error(w, "renewal unavailable", http.StatusInternalServerError)
		case "/web/shelf/sync":
			_, _ = w.Write([]byte(`{"bookProgress":[{"bookId":"b1","progress":38,
				"chapterUid":5,"chapterOffset":77,"chapterIdx":1,
				"updateTime":1700000004,"readingTime":90}]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	s := newProgressTestSession(t, srv)

	got, err := s.ReadingProgress("b1")
	if err != nil {
		t.Fatal(err)
	}
	want := CloudProgress{
		Progress: 38, ChapterUID: 5, ChapterOffset: 77,
		ChapterIndex: 1, UpdateTime: 1700000004, ReadingTime: 90,
	}
	if *got != want {
		t.Fatalf("progress = %#v, want %#v", *got, want)
	}
	if atomic.LoadInt32(&webCalls) != 1 {
		t.Fatalf("web calls = %d, want 1", webCalls)
	}
}

func TestReadingProgressNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/book/getProgress":
			_, _ = w.Write([]byte(`{"bookId":"b1"}`))
		case "/web/shelf/sync":
			_, _ = w.Write([]byte(`{"bookProgress":[{"bookId":"other","progress":10}]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	s := newProgressTestSession(t, srv)

	_, err := s.ReadingProgress("b1")
	if !errors.Is(err, ErrCloudProgressNotFound) {
		t.Fatalf("err = %v, want ErrCloudProgressNotFound", err)
	}
}

func TestBuildWebReadPayload(t *testing.T) {
	cp := CloudProgress{
		Progress:      120,
		ChapterUID:    0,
		ChapterOffset: -5,
		ChapterIndex:  3,
	}
	state := ProgressWriteState{
		PSVTS:          "ps-1",
		PCLTS:          "",
		Token:          "tok",
		AppID:          "app-1",
		Summary:        "一二三四五六七八九十一二三四五六七八九十多",
		ElapsedSeconds: 30,
		Now:            time.Unix(1700000000, 0),
		RandomInt:      func(int) int { return 7 },
	}
	payload, err := BuildWebReadPayload("b1", cp, state)
	if err != nil {
		t.Fatal(err)
	}
	if payload.AppID != "app-1" || payload.B != E("b1") || payload.C != E(0) {
		t.Fatalf("ids = %#v", payload)
	}
	if payload.CI != 3 || payload.CO != 0 || payload.PR != 100 {
		t.Fatalf("position/progress = %#v", payload)
	}
	if payload.PS != "ps-1" || payload.PC != E(int64(1700000000)) {
		t.Fatalf("session fields = %#v", payload)
	}
	if payload.CT != 1700000000 || payload.TS != 1700000000007 ||
		payload.RN != 7 || payload.RT != 30 {
		t.Fatalf("timing = %#v", payload)
	}
	wantSummary := string([]rune(state.Summary)[:20])
	if payload.SM != wantSummary {
		t.Fatalf("summary = %q, want %q", payload.SM, wantSummary)
	}
	sum := sha256.Sum256([]byte("1700000000007" + "7" + "tok"))
	if want := hex.EncodeToString(sum[:]); payload.SG != want {
		t.Fatalf("sg = %q, want %q", payload.SG, want)
	}
	wantSign := Sign(SortedQuery(map[string]any{
		"appId": payload.AppID, "b": payload.B, "c": payload.C,
		"ci": payload.CI, "co": payload.CO, "sm": payload.SM,
		"pr": payload.PR, "ct": payload.CT, "ps": payload.PS,
		"pc": payload.PC, "rt": payload.RT, "ts": payload.TS,
		"rn": payload.RN, "sg": payload.SG,
	}))
	if payload.S != wantSign {
		t.Fatalf("s = %q, want %q", payload.S, wantSign)
	}

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"appId", "b", "c", "ci", "co", "sm", "pr", "ct", "ps", "pc", "rt", "ts", "rn", "sg", "s"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("JSON body missing %q: %s", key, data)
		}
	}
}

func TestBuildWebReadPayloadDefaults(t *testing.T) {
	state := ProgressWriteState{
		PSVTS:     "ps-1",
		PCLTS:     "0",
		Now:       time.Unix(1700000000, 0),
		RandomInt: func(int) int { return 1 },
	}
	payload, err := BuildWebReadPayload("b1", CloudProgress{ChapterUID: 9}, state)
	if err != nil {
		t.Fatal(err)
	}
	if payload.AppID != WebAppID(UA) {
		t.Fatalf("appId = %q, want %q", payload.AppID, WebAppID(UA))
	}
	if payload.PC != E(int64(1700000000)) {
		t.Fatalf("pc = %q", payload.PC)
	}
	sum := sha256.Sum256([]byte("1700000000001" + "1" + DefaultReaderToken))
	if want := hex.EncodeToString(sum[:]); payload.SG != want {
		t.Fatalf("sg = %q, want %q", payload.SG, want)
	}
	if _, err := BuildWebReadPayload("b1", CloudProgress{}, ProgressWriteState{}); err == nil {
		t.Fatal("expected missing psvts error")
	}
}

func TestWebAppID(t *testing.T) {
	if got, want := WebAppID(UA), "wb115321887466h529830856"; got != want {
		t.Fatalf("WebAppID(UA) = %q, want %q", got, want)
	}
}

func TestWriteCloudProgressConfirmed(t *testing.T) {
	var requests int32
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		if r.Method != http.MethodPost || r.URL.Path != "/web/book/read" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(r.Body)
		body = string(data)
		_, _ = w.Write([]byte(`{"succ":1}`))
	}))
	defer srv.Close()
	s := newProgressTestSession(t, srv)
	state := ProgressWriteState{
		PSVTS:     "ps-1",
		PCLTS:     "1700000000",
		Now:       time.Unix(1700000000, 0),
		RandomInt: func(int) int { return 1 },
	}
	cp := CloudProgress{Progress: 50, ChapterUID: 2, ChapterOffset: 10, ChapterIndex: 1}

	if err := s.WriteCloudProgress("b1", cp, state, false); !errors.Is(err, ErrProgressWriteConfirmationRequired) {
		t.Fatalf("unconfirmed err = %v", err)
	}
	if err := s.WriteCloudProgress("b1", cp, ProgressWriteState{}, true); err == nil || !strings.Contains(err.Error(), "psvts") {
		t.Fatalf("invalid state err = %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 0 {
		t.Fatalf("write guards made %d HTTP request(s), want 0", got)
	}
	if err := s.WriteCloudProgress("b1", cp, state, true); err != nil {
		t.Fatalf("confirmed err = %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	for _, want := range []string{`"pr":50`, `"c":"`, `"ps":"ps-1"`, `"sg":"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %s: %s", want, body)
		}
	}
}
