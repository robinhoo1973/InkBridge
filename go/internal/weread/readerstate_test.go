package weread

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReaderProgressState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<script>window.__STATE__={"token":"tok-1","psvts":"ps-9","pclts":1700000000}</script>`))
	}))
	defer srv.Close()
	s := newProgressTestSession(t, srv)
	state, err := s.ReaderProgressState("b1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if state.PSVTS != "ps-9" || state.PCLTS != "1700000000" || state.Token != "tok-1" {
		t.Fatalf("state = %+v", state)
	}
}

func TestReaderProgressStateMissingPSVTS(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>no state</html>`))
	}))
	defer srv.Close()
	s := newProgressTestSession(t, srv)
	if _, err := s.ReaderProgressState("b1", 0); err == nil {
		t.Fatal("expected missing psvts error")
	}
}
