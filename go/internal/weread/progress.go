package weread

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CloudProgress is one WeRead cloud reading-progress record.
//
// Progress is the integer percentage 0-100 (1 means 1%, not complete);
// ReadingTime and UpdateTime are in seconds.
type CloudProgress struct {
	Progress      int
	ChapterUID    int
	ChapterOffset int
	ChapterIndex  int
	UpdateTime    int64
	ReadingTime   int64
	Finished      bool
}

var (
	// ErrCloudProgressNotFound reports that neither the web progress endpoint
	// nor the shelf sync payload contained an entry for the requested book.
	ErrCloudProgressNotFound = errors.New("未找到微信读书阅读进度")

	// ErrProgressWriteConfirmationRequired is returned unless the caller
	// passes an explicit confirm=true to WriteCloudProgress.
	ErrProgressWriteConfirmationRequired = errors.New("微信读书阅读进度写入需要显式确认（confirm=true）")
)

// FetchShelfProgress extracts every bookProgress row from the existing
// /web/shelf/sync payload used by FetchShelfBooks. It adds no request of its
// own beyond that shelf sync and is the safe, always-available read path.
func FetchShelfProgress(s *Session) (map[string]CloudProgress, error) {
	if s == nil {
		return nil, fmt.Errorf("微信读书未登录")
	}
	root, err := s.shelfRoot()
	if err != nil {
		return nil, err
	}
	out := map[string]CloudProgress{}
	for _, row := range asList(root["bookProgress"]) {
		m, _ := row.(map[string]any)
		if m == nil {
			continue
		}
		id := idField(m["bookId"])
		if id == "" {
			continue
		}
		out[id] = cloudProgressFromMap(m)
	}
	return out, nil
}

// ReadingProgress reads one book's cloud reading progress.
//
// It first tries GET /web/book/getProgress, the Web Reader endpoint used by the
// maintained finlater/weread.koplugin (weread/lib/client.lua:get_web_progress).
// That endpoint is public-source verified but not officially documented. If it
// fails or returns no progress node, the method falls back to the existing
// shelf-sync bookProgress payload through FetchShelfProgress.
func (s *Session) ReadingProgress(bookID string) (*CloudProgress, error) {
	if s == nil {
		return nil, fmt.Errorf("微信读书未登录")
	}
	id := strings.TrimSpace(bookID)
	if id == "" {
		return nil, fmt.Errorf("书籍 ID 为空")
	}

	rawURL := s.base() + "/web/book/getProgress?bookId=" + url.QueryEscape(id) +
		"&_=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	obj, webErr := s.RequestJSON(rawURL, nil, s.ReaderURL(id, nil), true)
	if webErr == nil {
		if node := findCloudProgressNode(obj, id, 0); node != nil {
			cp := cloudProgressFromMap(node)
			return &cp, nil
		}
		webErr = fmt.Errorf("响应中没有阅读进度字段")
	}

	shelf, shelfErr := FetchShelfProgress(s)
	if shelfErr != nil {
		return nil, fmt.Errorf("获取微信读书阅读进度失败（网页接口: %v；书架同步: %v）", webErr, shelfErr)
	}
	if cp, ok := shelf[id]; ok {
		return &cp, nil
	}
	return nil, fmt.Errorf("%w: 书籍 %s（网页接口: %v）", ErrCloudProgressNotFound, id, webErr)
}

// findCloudProgressNode locates a progress record in the shapes returned by
// /web/book/getProgress and the official /book/getprogress gateway (direct
// record, {"book": {...}}, or a list wrapper). Field aliases mirror those used
// by finlater/weread.koplugin's PositionMapper.normalize_remote.
func findCloudProgressNode(value any, bookID string, depth int) map[string]any {
	if depth > 7 {
		return nil
	}
	switch node := value.(type) {
	case []any:
		for _, item := range node {
			if found := findCloudProgressNode(item, bookID, depth+1); found != nil {
				return found
			}
		}
		return nil
	case map[string]any:
		if cloudProgressKey(node) != "" {
			id := idField(node["bookId"])
			if id == "" || id == bookID {
				return node
			}
		}
		// Prefer the documented gateway wrapper and common web-reader shapes,
		// then search the remaining keys in sorted order for determinism.
		preferred := []string{"book", "progress", "bookProgress", "readingProgress", "data"}
		for _, key := range preferred {
			if child, ok := node[key]; ok && child != nil {
				if found := findCloudProgressNode(child, bookID, depth+1); found != nil {
					return found
				}
			}
		}
		keys := make([]string, 0, len(node))
		for key := range node {
			skip := false
			for _, preferredKey := range preferred {
				if key == preferredKey {
					skip = true
					break
				}
			}
			if !skip {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			if found := findCloudProgressNode(node[key], bookID, depth+1); found != nil {
				return found
			}
		}
	}
	return nil
}

// cloudProgressKey returns the first progress-valued field present. Nested
// containers are skipped so a {"bookProgress": [...]} wrapper is not mistaken
// for a scalar progress record.
func cloudProgressKey(m map[string]any) string {
	for _, key := range []string{"progress", "readingProgress", "bookProgress"} {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		switch v.(type) {
		case map[string]any, []any:
			continue
		}
		return key
	}
	return ""
}

func cloudProgressFromMap(m map[string]any) CloudProgress {
	cp := CloudProgress{
		Progress:      clampProgress(firstIntField(m, "progress", "readingProgress", "bookProgress")),
		ChapterUID:    firstIntField(m, "chapterUid", "chapterId", "chapter_uid"),
		ChapterOffset: nonNegative(firstIntField(m, "chapterOffset", "chapterPos", "offset", "chapter_offset")),
		ChapterIndex:  nonNegative(firstIntField(m, "chapterIdx", "chapterIndex", "chapter_idx")),
		UpdateTime:    firstInt64Field(m, "updateTime", "updatedAt", "update_time"),
		ReadingTime:   firstInt64Field(m, "readingTime", "recordReadingTime", "reading_time"),
	}
	// The official gateway documents finishTime only when progress reaches
	// 100; shelf rows may omit it entirely, so treat 100% as finished too.
	cp.Finished = cp.Progress >= 100 || firstInt64Field(m, "finishTime") > 0
	return cp
}

func firstIntField(m map[string]any, keys ...string) int {
	for _, key := range keys {
		if v, ok := m[key]; ok && v != nil {
			return intField(v)
		}
	}
	return 0
}

func firstInt64Field(m map[string]any, keys ...string) int64 {
	for _, key := range keys {
		if v, ok := m[key]; ok && v != nil {
			return int64Field(v)
		}
	}
	return 0
}

func clampProgress(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func nonNegative(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// DefaultReaderToken is the fallback reader token used by the Web Reader
// progress reporter. It is a public client constant observed in
// finlater/weread.koplugin (weread/lib/protocol.lua), not an account secret.
const DefaultReaderToken = "3c5c8717f3daf09iop3423zafeqoi"

// ProgressWriteState carries the per-session values the observed Web Reader
// write body requires. PSVTS, PCLTS and Token come from a freshly opened
// reader page's window.__INITIAL_STATE__.reader object; cached values go stale.
type ProgressWriteState struct {
	PSVTS          string
	PCLTS          string
	Token          string
	AppID          string
	UserAgent      string
	Summary        string            // sm: short text near the position, capped at 20 runes
	ElapsedSeconds int64             // rt: active reading seconds since the previous report
	Now            time.Time         // injectable clock for deterministic payloads
	RandomInt      func(max int) int // injectable 0..max source for ts/rn
}

// WebReadPayload is the JSON body observed for POST /web/book/read. It is
// built only for inspection and tests; WriteCloudProgress never sends it while
// the endpoint and signature remain unverified.
type WebReadPayload struct {
	AppID string `json:"appId"`
	B     string `json:"b"`
	C     string `json:"c"`
	CI    int    `json:"ci"`
	CO    int    `json:"co"`
	SM    string `json:"sm"`
	PR    int    `json:"pr"`
	CT    int64  `json:"ct"`
	PS    string `json:"ps"`
	PC    string `json:"pc"`
	RT    int64  `json:"rt"`
	TS    int64  `json:"ts"`
	RN    int    `json:"rn"`
	SG    string `json:"sg"`
	S     string `json:"s"`
}

// BuildWebReadPayload constructs the observed /web/book/read body from a
// progress snapshot and reader-session state. It performs no I/O and is not a
// write path by itself.
func BuildWebReadPayload(bookID string, cp CloudProgress, state ProgressWriteState) (WebReadPayload, error) {
	id := strings.TrimSpace(bookID)
	if id == "" {
		return WebReadPayload{}, fmt.Errorf("书籍 ID 为空")
	}
	if strings.TrimSpace(state.PSVTS) == "" {
		return WebReadPayload{}, fmt.Errorf("缺少阅读会话 psvts，无法构建进度上报请求")
	}

	token := state.Token
	if token == "" {
		token = DefaultReaderToken
	}
	now := state.Now
	if now.IsZero() {
		now = time.Now()
	}
	random := state.RandomInt
	if random == nil {
		random = func(max int) int {
			if max <= 0 {
				return 0
			}
			return rand.IntN(max + 1)
		}
	}
	appID := state.AppID
	if appID == "" {
		userAgent := state.UserAgent
		if userAgent == "" {
			userAgent = UA
		}
		appID = WebAppID(userAgent)
	}

	ct := now.Unix()
	pc := state.PCLTS
	if pc == "" || pc == "0" {
		pc = E(ct)
	}
	payload := WebReadPayload{
		AppID: appID,
		B:     E(id),
		C:     E(cp.ChapterUID),
		CI:    nonNegative(cp.ChapterIndex),
		CO:    nonNegative(cp.ChapterOffset),
		SM:    truncateRunes(state.Summary, 20),
		PR:    clampProgress(cp.Progress),
		CT:    ct,
		PS:    state.PSVTS,
		PC:    pc,
		RT:    state.ElapsedSeconds,
		TS:    ct*1000 + int64(random(999)),
		RN:    random(999),
	}
	if payload.RT < 0 {
		payload.RT = 0
	}
	sum := sha256.Sum256([]byte(strconv.FormatInt(payload.TS, 10) + strconv.Itoa(payload.RN) + token))
	payload.SG = hex.EncodeToString(sum[:])
	payload.S = Sign(SortedQuery(map[string]any{
		"appId": payload.AppID,
		"b":     payload.B,
		"c":     payload.C,
		"ci":    payload.CI,
		"co":    payload.CO,
		"sm":    payload.SM,
		"pr":    payload.PR,
		"ct":    payload.CT,
		"ps":    payload.PS,
		"pc":    payload.PC,
		"rt":    payload.RT,
		"ts":    payload.TS,
		"rn":    payload.RN,
		"sg":    payload.SG,
	}))
	return payload, nil
}

// WebAppID reproduces the Web Reader appId derived from the User-Agent
// (first 12 space-separated parts, length mod 10; then a rolling 131-hash).
func WebAppID(userAgent string) string {
	if userAgent == "" {
		userAgent = UA
	}
	parts := strings.Fields(userAgent)
	if len(parts) > 12 {
		parts = parts[:12]
	}
	var prefix strings.Builder
	for _, part := range parts {
		prefix.WriteString(strconv.Itoa(len(part) % 10))
	}
	hash := uint64(0)
	for i := 0; i < len(userAgent); i++ {
		hash = (131*hash + uint64(userAgent[i])) & 0x7fffffff
	}
	return "wb" + prefix.String() + "h" + strconv.FormatUint(hash, 10)
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

// WriteCloudProgress is the guarded write entry point. It requires
// confirm=true, builds and validates the observed /web/book/read request
// model and sends it once with the caller's explicit confirmation. The caller
// must verify by reading the progress back; this method never retries.
func (s *Session) WriteCloudProgress(bookID string, cp CloudProgress, state ProgressWriteState, confirm bool) error {
	if s == nil {
		return fmt.Errorf("微信读书未登录")
	}
	if !confirm {
		return ErrProgressWriteConfirmationRequired
	}
	payload, err := BuildWebReadPayload(bookID, cp, state)
	if err != nil {
		return fmt.Errorf("无法构建进度上报请求: %w", err)
	}
	url := s.base() + "/web/book/read"
	body, _, err := s.Raw(url, payload, s.ReaderURL(bookID, cp.ChapterUID))
	if err != nil {
		return fmt.Errorf("微信读书进度写入失败: %w", err)
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return nil
	}
	var resp map[string]any
	if json.Unmarshal(body, &resp) != nil {
		// The write endpoint is not documented; the caller verifies via
		// getProgress, so a non-JSON 2xx body is not treated as failure.
		return nil
	}
	// The endpoint may return succ=0 for telemetry it still applied. Only
	// authentication failures are terminal here; the caller verifies by
	// reading the progress back.
	if code := errCode(resp); isAuthCode(code) {
		return fmt.Errorf("微信读书登录态已失效（错误码 %d），请重新扫码登录", code)
	}
	return nil
}
