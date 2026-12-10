package weread

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	we "github.com/robinhoo1973/go-weread"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

const (
	Origin = "https://weread.qq.com"
	UA     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/135.0.0.0 Safari/537.36 Edg/135.0.0.0"
)

// Tokens are the E-Ink client credentials shared with go-weread.
type Tokens struct {
	VID          string
	AccessToken  string
	RefreshToken string
}

// Session is the Go implementation of a WeRead session.
type Session struct {
	mu        sync.RWMutex
	authMu    sync.Mutex
	Cookies   map[string]string
	Tokens    *Tokens
	webInited bool
	client    *http.Client
	BaseURL   string
}

// NewSession builds a session from a Kindle plugin weread.lua file and/or the
// go-weread/native E-Ink account store. An empty settingsPath is allowed.
func NewSession(settingsPath string) (*Session, error) {
	s := &Session{
		Cookies: map[string]string{},
		client:  &http.Client{Timeout: 45 * time.Second},
		BaseURL: Origin,
	}
	if settingsPath != "" {
		if cfg, err := ParsePluginSettings(settingsPath); err == nil {
			s.Cookies = cfg
		}
	}
	if creds, err := we.LoadCredentials(""); err == nil {
		s.Tokens = &Tokens{VID: creds.VID, AccessToken: creds.AccessToken, RefreshToken: creds.RefreshToken}
	} else {
		s.Tokens = EinkTokens()
	}
	if s.Cookies["wr_skey"] == "" && s.Tokens == nil {
		return nil, fmt.Errorf("未登录微信读书：请先在 inkbridge 中扫码登录微信读书")
	}
	return s, nil
}

func (s *Session) SetHTTPClient(c *http.Client) { s.client = c }

// Asset downloads an image/resource. Third-party hosts never receive the
// WeRead cookie jar; only weread.qq.com uses the authenticated session.
func (s *Session) Asset(rawURL, referer string) ([]byte, error) {
	rawURL = normalizeAssetURL(strings.TrimSpace(rawURL))
	if strings.HasPrefix(rawURL, "//") {
		// Some cover entries are protocol-relative; default to HTTPS.
		rawURL = "https:" + rawURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("不支持的资源地址: %s", rawURL)
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "weread.qq.com" || strings.HasSuffix(host, ".weread.qq.com") {
		body, _, err := s.Raw(rawURL, nil, referer)
		return body, err
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Referer", referer)
	// Ask for formats the GUI/EPUB writer can actually decode. AVIF is not
	// supported by either and would otherwise be cached/linked as a broken
	// image; the explicit list still lets CDNs pick WebP where available.
	req.Header.Set("Accept", "image/webp,image/png,image/jpeg,image/gif,image/bmp,image/*;q=0.8")
	resp, err := s.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
	}
	return io.ReadAll(resp.Body)
}

// normalizeAssetURL repairs malformed image URLs found in WeRead chapter
// HTML: a missing slash after the scheme and the non-resolving
// res.wereawvqq.com host (the real CDN is res.weread.qq.com).
func normalizeAssetURL(rawURL string) string {
	if strings.HasPrefix(rawURL, "https:/") && !strings.HasPrefix(rawURL, "https://") {
		rawURL = "https://" + strings.TrimPrefix(rawURL, "https:/")
	} else if strings.HasPrefix(rawURL, "http:/") && !strings.HasPrefix(rawURL, "http://") {
		rawURL = "http://" + strings.TrimPrefix(rawURL, "http:/")
	}
	if strings.Contains(rawURL, "res.wereawvqq.com") {
		rawURL = strings.ReplaceAll(rawURL, "res.wereawvqq.com", "res.weread.qq.com")
	}
	return rawURL
}

func (s *Session) base() string {
	if s.BaseURL != "" {
		return strings.TrimRight(s.BaseURL, "/")
	}
	return Origin
}

// ParsePluginSettings extracts cookies from the Kindle plugin weread.lua settings.
func ParsePluginSettings(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := string(data)
	cookies := map[string]string{}
	blockRE := regexp.MustCompile(`(?s)\["cookies"\] = \{(.*?)\n\s*\},`)
	if m := blockRE.FindStringSubmatch(text); m != nil {
		pairRE := regexp.MustCompile(`\["(\w+)"\] = "([^"]*)"`)
		for _, pair := range pairRE.FindAllStringSubmatch(m[1], -1) {
			cookies[pair[1]] = pair[2]
		}
	}
	return cookies, nil
}

// EinkTokens mirrors omni_eink_tokens.
func EinkTokens() *Tokens {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	accounts := []string{"default"}
	if env := os.Getenv("WEREAD_ACCOUNT"); env != "" && env != "default" {
		accounts = append([]string{env}, accounts...)
	}
	var roots []string
	if env := os.Getenv("WEREAD_CONFIG_DIR"); env != "" {
		roots = append(roots, filepath.Join(env, "accounts"), env)
	}
	roots = append(roots, filepath.Join(home, ".config", "weread", "accounts"))
	seen := map[string]bool{}
	for _, root := range roots {
		for _, account := range accounts {
			path := filepath.Join(root, account, "clients", "eink.json")
			if seen[path] {
				continue
			}
			seen[path] = true
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var doc struct {
				Eink struct {
					VID          string `json:"vid"`
					AccessToken  string `json:"accessToken"`
					RefreshToken string `json:"refreshToken"`
				} `json:"eink"`
			}
			if json.Unmarshal(data, &doc) != nil {
				continue
			}
			if doc.Eink.VID != "" && doc.Eink.AccessToken != "" && doc.Eink.RefreshToken != "" {
				return &Tokens{VID: doc.Eink.VID, AccessToken: doc.Eink.AccessToken, RefreshToken: doc.Eink.RefreshToken}
			}
		}
	}
	return nil
}

func (s *Session) cookieHeader() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.Cookies))
	for key := range s.Cookies {
		keys = append(keys, key)
	}
	// Map order is intentionally arbitrary; the HTTP Cookie header has no
	// required ordering and WeRead accepts it.
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+s.Cookies[key])
	}
	return strings.Join(parts, "; ")
}

// Cookie returns one session cookie without exposing the underlying map.
func (s *Session) Cookie(name string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Cookies[name]
}

// EnsureAuth mirrors ensure_auth. Auth attempts are serialized by authMu,
// but the state lock is only held while reading or publishing tokens and
// cookies, so unrelated requests never block for the HTTP timeouts.
func (s *Session) EnsureAuth() {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.mu.RLock()
	need := s.Tokens != nil && !s.webInited
	s.mu.RUnlock()
	if !need {
		return
	}
	if err := s.initWebCookies(); err != nil {
		if s.refreshNativeTokens() {
			_ = s.initWebCookies()
		}
	}
}

// refreshNativeTokens mints a fresh access token through go-weread when the
// web-reader exchange rejects an expired token.
func (s *Session) refreshNativeTokens() bool {
	creds, err := we.LoadCredentials("")
	if err != nil {
		return false
	}
	client, err := we.NewMobileClient(*creds)
	if err != nil {
		return false
	}
	client.CredentialsPath = we.CredentialsPath()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fresh, err := client.Refresh(ctx)
	if err != nil {
		return false
	}
	s.mu.Lock()
	s.Tokens = &Tokens{VID: fresh.VID, AccessToken: fresh.AccessToken, RefreshToken: fresh.RefreshToken}
	s.mu.Unlock()
	return true
}

// InitWebCookies exchanges E-Ink tokens for a web wr_skey.
func (s *Session) InitWebCookies() error {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	return s.initWebCookies()
}

// initWebCookies performs the exchange. authMu is held for the whole attempt,
// preventing duplicate exchanges; the state lock is released during I/O.
func (s *Session) initWebCookies() error {
	s.mu.Lock()
	if s.webInited || s.Tokens == nil {
		s.mu.Unlock()
		return fmt.Errorf("无可用微信读书登录令牌")
	}
	tokens := *s.Tokens
	s.mu.Unlock()
	payload, _ := json.Marshal(map[string]any{
		"vid": tokens.VID, "skey": tokens.AccessToken,
		"rt": tokens.RefreshToken, "pf": 2, "ql": false,
	})
	req, err := http.NewRequest(http.MethodPost, s.base()+"/web/login/session/init", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("Origin", s.base())
	req.Header.Set("Referer", Origin+"/")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, req.URL)
	}
	body, _ := io.ReadAll(resp.Body)
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		return err
	}
	if !success(data["success"]) {
		return fmt.Errorf("微信读书网页会话建立失败")
	}
	allowed := map[string]bool{"wr_vid": true, "wr_skey": true, "wr_rt": true, "wr_pf": true, "wr_ql": true}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.webInited {
		return nil
	}
	for _, c := range resp.Cookies() {
		if allowed[c.Name] {
			s.Cookies[c.Name] = c.Value
		}
	}
	if s.Cookies["wr_skey"] == "" {
		return fmt.Errorf("微信读书网页会话未返回 wr_skey")
	}
	s.webInited = true
	return nil
}

// Raw performs an authenticated request. The reference implementation sends a
// JSON body when data is non-nil; that matters for chapter shard requests.
func (s *Session) Raw(rawURL string, data any, referer string) ([]byte, http.Header, error) {
	return s.RawContext(context.Background(), rawURL, data, referer)
}

// RawContext is Raw with request cancellation. Existing Raw callers keep the
// background context; chapter shard fetching can cancel the HTTP request.
func (s *Session) RawContext(ctx context.Context, rawURL string, data any, referer string) ([]byte, http.Header, error) {
	var body io.Reader
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			return nil, nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, body)
	if err != nil {
		return nil, nil, err
	}
	if data != nil {
		req.Method = http.MethodPost
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
		req.Header.Set("Origin", s.base())
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Cookie", s.cookieHeader())
	req.Header.Set("Referer", referer)

	resp, err := s.do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, rawURL)
	}
	out, err := io.ReadAll(resp.Body)
	return out, resp.Header, err
}

func (s *Session) do(req *http.Request) (*http.Response, error) {
	resp, err := s.client.Do(req)
	if err == nil {
		return resp, nil
	}
	if os.Getenv("INKBRIDGE_INSECURE_SSL") != "1" || !strings.Contains(strings.ToLower(err.Error()), "certificate") {
		return nil, err
	}
	clone := *s.client
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // opt-in only
	clone.Transport = transport
	return clone.Do(req)
}

func (s *Session) Renew() error {
	body, _, err := s.Raw(s.base()+"/web/login/renewal", map[string]any{"rq": "%2Fweb%2Fbook%2Fread", "ql": false}, Origin+"/")
	if err != nil {
		return err
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil {
		data = map[string]any{}
	}
	if !success(data["succ"]) {
		return fmt.Errorf("微信读书登录态续期失败，请在 Kindle 上打开 weread 插件并重新扫码登录")
	}
	return nil
}

func (s *Session) hasTokens() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Tokens != nil
}

// reinitWebAuth refreshes native tokens and re-establishes the web cookie.
func (s *Session) reinitWebAuth() error {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.refreshNativeTokens()
	s.mu.Lock()
	s.webInited = false
	s.mu.Unlock()
	return s.initWebCookies()
}

func (s *Session) RequestJSON(rawURL string, data any, referer string, retry bool) (any, error) {
	body, _, err := s.Raw(rawURL, data, referer)
	var obj any
	if err == nil {
		err = json.Unmarshal(body, &obj)
	}
	if err != nil {
		if retry {
			if renewErr := s.Renew(); renewErr == nil {
				return s.RequestJSON(rawURL, data, referer, false)
			}
		}
		return nil, err
	}
	if m, ok := obj.(map[string]any); ok {
		code := errCode(m)
		if isAuthCode(code) {
			if !retry {
				return nil, fmt.Errorf("微信读书登录态已失效（错误码 %d），请重新扫码登录", code)
			}
			if s.hasTokens() {
				if err := s.reinitWebAuth(); err != nil {
					if err := s.Renew(); err != nil {
						return nil, err
					}
				}
			} else if err := s.Renew(); err != nil {
				return nil, err
			}
			rebuilt, err := s.RequestJSON(rawURL, data, referer, false)
			if err != nil {
				return nil, err
			}
			if m2, ok := rebuilt.(map[string]any); ok && isAuthCode(errCode(m2)) {
				return nil, fmt.Errorf("微信读书登录态已失效（错误码 %d），请重新扫码登录", errCode(m2))
			}
			return rebuilt, nil
		}
	}
	return obj, nil
}

func (s *Session) RequestText(rawURL, referer string, retry bool) (string, error) {
	body, _, err := s.Raw(rawURL, nil, referer)
	if err != nil {
		if retry {
			if renewErr := s.Renew(); renewErr == nil {
				return s.RequestText(rawURL, referer, false)
			}
		}
		return "", err
	}
	return string(body), nil
}

func (s *Session) ReaderURL(bookID string, chapterUID any) string {
	out := s.base() + "/web/reader/" + E(bookID)
	if chapterUID != nil {
		out += "k" + E(chapterUID)
	}
	return out
}

func (s *Session) ReaderState(bookID string, chapterUID any) (string, error) {
	url := s.ReaderURL(bookID, chapterUID)
	page, err := s.RequestText(url, url, true)
	if err != nil {
		return "", err
	}
	m := readerPSVTS.FindStringSubmatch(page)
	if m == nil {
		return "", fmt.Errorf("无法获取阅读会话 psvts: %s", bookID)
	}
	return m[1], nil
}

func (s *Session) Chapters(bookID string) ([]map[string]any, error) {
	obj, err := s.RequestJSON(s.base()+"/web/book/chapterInfos", map[string]any{"bookIds": []string{bookID}}, s.ReaderURL(bookID, nil), true)
	if err != nil {
		return nil, err
	}
	root, _ := obj.(map[string]any)
	var payload map[string]any
	if data, ok := root["data"].([]any); ok && len(data) > 0 {
		payload, _ = data[0].(map[string]any)
	}
	var out []map[string]any
	updated, _ := payload["updated"].([]any)
	for _, item := range updated {
		ch, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if ch["chapterUid"] == nil {
			continue
		}
		// The service treats missing wordCount as 0 and accepts >= 0.
		out = append(out, ch)
	}
	return out, nil
}

func (s *Session) Shard(bookID string, chapterUID any, psvts, endpoint string, style bool) (string, error) {
	return s.ShardContext(context.Background(), bookID, chapterUID, psvts, endpoint, style)
}

// ShardContext is Shard with a cancellable HTTP request while preserving the
// existing Source.Shard interface for all other implementations.
func (s *Session) ShardContext(ctx context.Context, bookID string, chapterUID any, psvts, endpoint string, style bool) (string, error) {
	ct := time.Now().Unix()
	if E(ct) == psvts {
		ct++
	}
	random := randomInt(0, 9999)
	params := map[string]any{
		"b": E(bookID), "c": E(chapterUID),
		"r":  strconv.Itoa(random * random),
		"ct": strconv.FormatInt(ct, 10), "ps": psvts,
		"pc": E(ct), "sc": 1, "prevChapter": false,
		"st": 0,
	}
	if style {
		params["st"] = 1
	}
	params["s"] = Sign(SortedQuery(params))
	raw, _, err := s.RawContext(ctx, s.base()+"/web/book/chapter/"+endpoint, params, s.ReaderURL(bookID, chapterUID))
	if err != nil {
		return "", err
	}
	text := string(raw)
	if strings.HasPrefix(text, `"`) {
		var decoded string
		if json.Unmarshal(raw, &decoded) == nil {
			text = decoded
		}
	}
	if text == "{}" || text == "" {
		return "", fmt.Errorf("%s 返回空内容: %s/%v", endpoint, bookID, chapterUID)
	}
	return text, nil
}

func (s *Session) shelfRoot() (map[string]any, error) {
	obj, err := s.RequestJSON(s.base()+"/web/shelf/sync?synckey=0&lectureSynckey=0", nil, Origin+"/", true)
	if err != nil {
		return nil, err
	}
	root, _ := obj.(map[string]any)
	return root, nil
}

func (s *Session) Shelf() ([]map[string]any, error) {
	root, err := s.shelfRoot()
	if err != nil {
		return nil, err
	}
	books, _ := root["books"].([]any)
	var out []map[string]any
	for _, item := range books {
		if book, ok := item.(map[string]any); ok && book["bookId"] != nil {
			out = append(out, book)
		}
	}
	return out, nil
}

// FetchShelfBooks mirrors fetch_shelf_books.
func FetchShelfBooks(s *Session) ([]*model.Book, error) {
	root, err := s.shelfRoot()
	if err != nil {
		return nil, err
	}
	items, _ := root["books"].([]any)
	progress := map[string]map[string]any{}
	if rows, ok := root["bookProgress"].([]any); ok {
		for _, row := range rows {
			m, ok := row.(map[string]any)
			if !ok {
				continue
			}
			id := idField(m["bookId"])
			if id != "" {
				progress[id] = m
			}
		}
	}
	out := make([]*model.Book, 0, len(items))
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok || raw["bookId"] == nil {
			continue
		}
		bid := fmt.Sprint(raw["bookId"])
		title := stringOr(raw["title"], bid)
		b := &model.Book{
			BookID: bid, Title: title, Author: stringOr(raw["author"], ""),
			CoverURL: stringOr(raw["cover"], ""), Format: stringOr(raw["format"], ""),
			Source: "remote", Status: "未下载",
		}
		if p := progress[bid]; p != nil {
			b.ReadingProgress = intField(p["progress"])
			b.ReadingUpdated = int64Field(p["updateTime"])
		}
		out = append(out, b)
	}
	return out, nil
}

func stringOr(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	s := fmt.Sprint(v)
	if s == "" || s == "<nil>" {
		return fallback
	}
	return s
}

func success(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x == 1
	case string:
		return x == "1"
	case json.Number:
		return x.String() == "1"
	default:
		return false
	}
}

func errCode(m map[string]any) int64 {
	for _, key := range []string{"errCode", "errcode"} {
		switch v := m[key].(type) {
		case float64:
			return int64(v)
		case json.Number:
			n, _ := v.Int64()
			return n
		case string:
			n, _ := strconv.ParseInt(v, 10, 64)
			return n
		}
	}
	return 0
}

func isAuthCode(code int64) bool {
	return code == -2010 || code == -2012 || code == -2013
}

func CheckedBody(text string) (string, error) {
	if text == "" {
		// Optional shards are passed as empty strings.
		return "", nil
	}
	if len(text) < 32 {
		return "", fmt.Errorf("章节分片过短: %d", len(text))
	}
	body := text[32:]
	if strings.ToUpper(text[:32]) != strings.ToUpper(MD5Hex(body)) {
		return "", fmt.Errorf("章节分片 MD5 校验失败")
	}
	return body, nil
}

func SwapPositions(encoded string) []int {
	chars := []rune(encoded)
	length := len(chars)
	if length < 4 {
		return nil
	}
	if length < 11 {
		return []int{0, 2}
	}
	n := 4
	if (length+9)/10 < 4 {
		n = (length + 9) / 10
	}
	tmp := ""
	for i := length; i > length-n; i-- {
		byteVal := int(chars[i-1])
		bits := ""
		for byteVal > 0 {
			bits = strconv.Itoa(byteVal%2) + bits
			byteVal /= 2
		}
		v, _ := strconv.ParseInt(bits, 4, 64)
		if bits == "" {
			v = 0
		}
		tmp += strconv.FormatInt(v, 10)
	}
	m := length - n - 2
	if m <= 0 {
		return nil
	}
	step := len(strconv.Itoa(m))
	var result []int
	for j := 1; len(result) < 10 && j+step-1 <= len(tmp); {
		v, _ := strconv.Atoi(tmp[j-1 : j+step-1])
		result = append(result, v%m)
		end2 := j + step
		if end2 > len(tmp) {
			end2 = len(tmp)
		}
		if j < len(tmp) {
			v2, _ := strconv.Atoi(tmp[j:end2])
			result = append(result, v2%m)
		}
		j += step
	}
	return result
}

func replaceInvalidUTF8(data []byte) string {
	var b strings.Builder
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
			data = data[1:]
			continue
		}
		b.WriteRune(r)
		data = data[size:]
	}
	return b.String()
}

func DecodeEncoded(body string) (string, error) {
	if body == "" {
		return "", nil
	}
	encoded := []rune(body)[1:]
	chars := append([]rune(nil), encoded...)
	positions := SwapPositions(string(encoded))
	for i := len(positions) - 1; i > 0; i -= 2 {
		for k := 1; k >= 0; k-- {
			left := positions[i] + k
			right := positions[i-1] + k
			if left >= 0 && left < len(chars) && right >= 0 && right < len(chars) {
				chars[left], chars[right] = chars[right], chars[left]
			}
		}
	}
	s := strings.NewReplacer("-", "+", "_", "/").Replace(string(chars))
	if pad := len(s) % 4; pad != 0 {
		s += strings.Repeat("=", 4-pad)
	}
	s = regexp.MustCompile(`[^A-Za-z0-9+/=]`).ReplaceAllString(s, "")
	out, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	return replaceInvalidUTF8(out), nil
}

func (s *Session) DecodeShards(shards ...string) (string, error) {
	return DecodeShards(shards...)
}

func DecodeShards(shards ...string) (string, error) {
	var bodies strings.Builder
	for _, shard := range shards {
		body, err := CheckedBody(shard)
		if err != nil {
			return "", err
		}
		bodies.WriteString(body)
	}
	return DecodeEncoded(bodies.String())
}

func randomInt(min, max int) int {
	if max <= min {
		return min
	}
	return min + int(time.Now().UnixNano()%int64(max-min+1))
}
