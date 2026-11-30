package omni

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// Find mirrors omni_path. It prefers the app-managed install over a global
// binary, while still accepting WEREAD_OMNI/PATH.
func Find(stateDir string) string {
	home, _ := os.UserHomeDir()
	candidates := []string{
		os.Getenv("WEREAD_OMNI"),
		filepath.Join(stateDir, "node22", "weread-omni.cmd"),
		filepath.Join(stateDir, "node22", "bin", "weread-omni"),
		filepath.Join(stateDir, "node22", "node_modules", ".bin", "weread-omni.cmd"),
		filepath.Join(stateDir, "node22", "node_modules", ".bin", "weread-omni"),
		filepath.Join(home, ".local", "bin", "weread-omni"),
		filepath.Join(home, ".local", "bin", "weread-omni.cmd"),
	}
	if p, err := exec.LookPath("weread-omni"); err == nil {
		candidates = append(candidates, p)
	}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() {
			continue
		}
		if runtime.GOOS == "windows" {
			ext := strings.ToLower(filepath.Ext(cand))
			if ext != ".cmd" && ext != ".bat" && ext != ".exe" {
				continue
			}
		}
		return cand
	}
	return ""
}

func command(omni string, args ...string) *exec.Cmd {
	if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(omni), ".cmd") {
		root := filepath.Dir(omni)
		cli := filepath.Join(root, "node_modules", "weread-omni", "dist", "cli.js")
		node := filepath.Join(root, "node.exe")
		if info, err := os.Stat(node); err != nil || info.IsDir() {
			if p, err := exec.LookPath("node"); err == nil {
				node = p
			} else {
				node = ""
			}
		}
		if node != "" {
			if info, err := os.Stat(cli); err == nil && !info.IsDir() {
				return exec.Command(node, append([]string{cli}, args...)...)
			}
		}
		return exec.Command("cmd", append([]string{"/c", omni}, args...)...)
	}
	return exec.Command(omni, args...)
}

func env() []string {
	out := append([]string(nil), os.Environ()...)
	hasCA := false
	for _, item := range out {
		if strings.HasPrefix(item, "NODE_OPTIONS=") && strings.Contains(item, "--use-system-ca") {
			hasCA = true
		}
	}
	if !hasCA {
		out = append(out, "NODE_OPTIONS=--use-system-ca")
	}
	return out
}

func envFor(stateDir string) []string {
	out := env()
	path := os.Getenv("PATH")
	for _, dir := range []string{filepath.Join(stateDir, "node22", "bin"), filepath.Join(stateDir, "node22")} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			path = dir + string(os.PathListSeparator) + path
		}
	}
	replaced := false
	for i, item := range out {
		if len(item) >= 5 && strings.EqualFold(item[:5], "PATH=") {
			out[i] = "PATH=" + path
			replaced = true
			break
		}
	}
	if !replaced {
		out = append(out, "PATH="+path)
	}
	return out
}

func run(stateDir, omni string, timeout time.Duration, args ...string) (string, string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := command(omni, args...)
	cmd = exec.CommandContext(ctx, cmd.Args[0], cmd.Args[1:]...)
	cmd.Env = envFor(stateDir)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			return stdout.String(), stderr.String(), code, err
		}
	}
	return stdout.String(), stderr.String(), code, nil
}

// LoggedIn mirrors omni_logged_in with a token fallback for transient doctor
// failures.
func LoggedIn(stateDir string) bool {
	omni := Find(stateDir)
	if omni == "" {
		return false
	}
	stdout, stderr, code, err := run(stateDir, omni, 90*time.Second, "doctor", "--json")
	if err == nil && code == 0 {
		return true
	}
	text := strings.ToLower(stdout + stderr)
	if strings.Contains(text, "no weread accounts") || strings.Contains(text, "no accounts") ||
		strings.Contains(text, "login required") || strings.Contains(text, "unauthenticated") {
		return false
	}
	return weread.EinkTokens() != nil
}

// SupportsPrivate probes review add --help and fails closed.
func SupportsPrivate(stateDir string) bool {
	omni := Find(stateDir)
	if omni == "" {
		return false
	}
	stdout, stderr, code, err := run(stateDir, omni, 30*time.Second, "review", "add", "--help")
	if err != nil || code != 0 {
		return false
	}
	return strings.Contains(stdout+stderr, "--private")
}

// Healthy reports whether the found CLI can run `--version` (catches the
// corrupted wrapper/dist case that the Python installer repairs).
func Healthy(stateDir string) bool {
	omni := Find(stateDir)
	if omni == "" {
		return false
	}
	_, _, code, err := run(stateDir, omni, 30*time.Second, "--version")
	return err == nil && code == 0
}

// LoginSession streams the `weread-omni login` QR to a GUI/TUI without a TTY.
type LoginSession struct {
	cmd  *exec.Cmd
	done chan struct{}
	mu   sync.Mutex
	qr   []string
	logs []string
	err  error
}

// StartLogin launches `weread-omni login` with piped output.
func StartLogin(stateDir string) (*LoginSession, error) {
	omni := Find(stateDir)
	if omni == "" {
		return nil, fmt.Errorf("未找到 weread-omni")
	}
	cmd := command(omni, "login")
	cmd.Env = envFor(stateDir)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	session := &LoginSession{cmd: cmd, done: make(chan struct{})}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go session.consume(stderr, true)
	go session.consume(stdout, false)
	go func() {
		session.err = cmd.Wait()
		close(session.done)
	}()
	return session, nil
}

func (l *LoginSession) consume(r io.Reader, _ bool) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		l.mu.Lock()
		if strings.ContainsAny(line, "▀▄█") {
			l.qr = append(l.qr, line)
		} else {
			l.logs = append(l.logs, line)
			if len(l.logs) > 500 {
				l.logs = l.logs[len(l.logs)-500:]
			}
		}
		l.mu.Unlock()
	}
}

// QR returns the QR lines drawn so far.
func (l *LoginSession) QR() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.qr...)
}

// ErrorText returns the last non-QR log lines.
func (l *LoginSession) ErrorText() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := make([]string, 0, 12)
	for _, line := range l.logs {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	return strings.Join(lines, "\n")
}

// Done closes when the process exits.
func (l *LoginSession) Done() <-chan struct{} { return l.done }

// Err returns the process exit error after Done closes.
func (l *LoginSession) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Stop terminates the login process if it is still running.
func (l *LoginSession) Stop() {
	if l.cmd.Process != nil {
		_ = l.cmd.Process.Kill()
	}
}

// Login runs the interactive QR login.
func Login(stateDir string) error {
	omni := Find(stateDir)
	if omni == "" {
		return fmt.Errorf("未找到 weread-omni")
	}
	if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return fmt.Errorf("扫码登录需要交互式终端")
	}
	cmd := command(omni, "login")
	cmd.Env = envFor(stateDir)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// JSON runs the CLI and parses the first JSON object/array.
func JSON(stateDir string, args ...string) (any, error) {
	omni := Find(stateDir)
	if omni == "" {
		return nil, fmt.Errorf("未找到 weread-omni")
	}
	stdout, stderr, code, err := run(stateDir, omni, 180*time.Second, append(args, "--json")...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("%s", strings.TrimSpace(stdout+stderr))
	}
	start := strings.Index(stdout, "{")
	if start < 0 {
		start = strings.Index(stdout, "[")
	}
	if start < 0 {
		return nil, fmt.Errorf("weread-omni 未返回 JSON: %s", stdout)
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(stdout[start:]))
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("weread-omni 返回的 JSON 无法解析: %s", stdout)
	}
	return v, nil
}

// Search mirrors wr_search for the note upload path.
func Search(session *weread.Session, bookID string, chapterUID int, keyword string) []map[string]any {
	kw := strings.Join(strings.Fields(keyword), " ")
	if kw == "" {
		return nil
	}
	query := fmt.Sprintf("bookId=%s&chapterUid=%d&keyword=%s&posBegin=0&posEnd=0&mode=scrollDown&count=50",
		bookID, chapterUID, queryEscape(kw))
	url := weread.Origin + "/web/book/search_v2?" + query
	obj, err := session.RequestJSON(url, nil, session.ReaderURL(bookID, chapterUID), true)
	if err != nil {
		return nil
	}
	root, _ := obj.(map[string]any)
	rows, _ := root["results"].([]any)
	var out []map[string]any
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok || intValue(m["chapterUid"]) != chapterUID {
			continue
		}
		words, _ := m["matchWords"].([]any)
		for _, w := range words {
			item, ok := w.(map[string]any)
			if !ok {
				continue
			}
			start, ok1 := item["posBegin"].(float64)
			end, ok2 := item["posEnd"].(float64)
			word, ok3 := item["word"].(string)
			if ok1 && ok2 && ok3 && end > start {
				out = append(out, map[string]any{
					"range":    fmt.Sprintf("%d-%d", int64(start), int64(end)),
					"markText": word,
				})
			}
		}
	}
	return out
}

func queryEscape(s string) string {
	// Python urllib.parse.urlencode uses quote_plus; keep spaces as '+'.
	return strings.ReplaceAll(urlQueryEscape(s), "%20", "+")
}

func urlQueryEscape(s string) string {
	const upper = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upper[c>>4])
		b.WriteByte(upper[c&15])
	}
	return b.String()
}

func intValue(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}

// Upload mirrors upload_records. It returns success, skipped, failed.
func Upload(stateDir, settingsPath string, b *model.Book, records []notes.Record, ledger map[string]any, save func() error) (int, int, int) {
	if len(records) == 0 {
		return 0, 0, 0
	}
	omni := Find(stateDir)
	if omni == "" {
		return 0, 0, len(records)
	}
	if !LoggedIn(stateDir) {
		if err := Login(stateDir); err != nil {
			return 0, 0, len(records)
		}
	}
	session, err := weread.NewSession(settingsPath)
	if err != nil {
		return 0, 0, len(records)
	}
	chapters, err := session.Chapters(b.BookID)
	if err != nil || len(chapters) == 0 {
		return 0, 0, len(records)
	}
	private := SupportsPrivate(stateDir)
	ann, _ := ledger["annotations"].(map[string]any)
	if ann == nil {
		ann = map[string]any{}
		ledger["annotations"] = ann
	}
	ok, skipped, failed := 0, 0, 0
	for _, r := range records {
		if !r.Matched {
			skipped++
			continue
		}
		ch := BestChapter(r.ChapterTitle, chapters)
		if ch == nil {
			skipped++
			continue
		}
		uid := chapterUID(ch)
		if uid == 0 {
			skipped++
			continue
		}
		matches := Search(session, b.BookID, uid, r.Text)
		if len(matches) == 0 {
			probe := strings.TrimSpace(strings.Join(strings.Fields(r.Text), " "))
			if len([]rune(probe)) > 24 {
				probe = string([]rune(probe)[:24])
			}
			if len([]rune(probe)) >= 8 {
				matches = Search(session, b.BookID, uid, probe)
			}
		}
		if len(matches) != 1 {
			skipped++
			continue
		}
		m := matches[0]
		rng := fmt.Sprint(m["range"])
		mark := fmt.Sprint(m["markText"])
		if _, err := JSON(stateDir, "notes", "add-bookmark", b.BookID, strconv.Itoa(uid), rng, mark); err != nil {
			failed++
			continue
		}
		if r.Note != "" && private {
			if _, err := JSON(stateDir, "review", "add", b.BookID, r.Note,
				"--range", rng, "--abstract", mark, "--chapter-uid", strconv.Itoa(uid), "--private"); err != nil {
				failed++
				continue
			}
		}
		ann[r.Key] = map[string]any{"book_id": b.BookID, "text": r.Text, "range": rng, "uploaded_at": time.Now().Unix()}
		if save != nil {
			if err := save(); err != nil {
				failed++
				continue
			}
		}
		ok++
		time.Sleep(400 * time.Millisecond)
	}
	return ok, skipped, failed
}

// BestChapter mirrors best_chapter.
func BestChapter(localTitle string, chapters []map[string]any) map[string]any {
	lt := util.NormTitle(localTitle)
	if lt == "" {
		return nil
	}
	var best map[string]any
	bestScore := -1.0
	for _, ch := range chapters {
		ct := util.NormTitle(chapterTitle(ch))
		if ct == "" {
			continue
		}
		if ct == lt {
			return ch
		}
		score := clippings.SequenceRatio([]rune(ct), []rune(lt))
		if score > bestScore {
			best, bestScore = ch, score
		}
	}
	for _, ch := range chapters {
		ct := util.NormTitle(chapterTitle(ch))
		if ct != "" && (strings.Contains(lt, ct) || strings.Contains(ct, lt)) {
			return ch
		}
	}
	if bestScore >= 0.7 {
		return best
	}
	return nil
}

func chapterTitle(ch map[string]any) string {
	for _, key := range []string{"title", "chapterTitle", "name"} {
		if v, ok := ch[key]; ok {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func chapterUID(ch map[string]any) int {
	for _, key := range []string{"chapterUid", "chapter_uid", "uid", "chapterId"} {
		if v, ok := ch[key]; ok {
			if n := intValue(v); n != 0 {
				return n
			}
		}
	}
	return 0
}
