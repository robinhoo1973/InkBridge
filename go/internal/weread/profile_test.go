package weread

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProfile(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/web/user", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("userVid") != "777" {
			t.Errorf("userVid = %q", r.URL.Query().Get("userVid"))
		}
		_, _ = w.Write([]byte(`{"userVid":777,"name":"读者","avatar":"https://thirdwx.qlogo.cn/a.png"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := &Session{Cookies: map[string]string{"wr_skey": "x", "wr_vid": "777"}, client: srv.Client(), BaseURL: srv.URL}
	p, err := s.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if p.VID != "777" || p.Name != "读者" || p.Avatar == "" {
		t.Fatalf("profile = %#v", p)
	}
}
