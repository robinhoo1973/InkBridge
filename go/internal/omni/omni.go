// Package omni adapts the native go-weread client to InkBridge's UI/service
// layer. It no longer launches Node.js or weread-omni.
package omni

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	we "github.com/robinhoo1973/go-weread"

	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/notes"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// LoggedIn reports whether native WeRead credentials are stored.
func LoggedIn(_ string) bool {
	_, err := we.LoadCredentials("")
	return err == nil
}

// SupportsPrivate is always true for the native mobile API.
func SupportsPrivate(_ string) bool { return true }

// ErrorText expands an error with WeRead login guidance.
func ErrorText(err error) string {
	if err == nil {
		return ""
	}
	return weread.LoginFailureHelp(err.Error())
}

// LoginSession wraps the go-weread streaming login.
type LoginSession struct {
	inner *we.LoginSession
}

// StartLogin begins a native QR login.
func StartLogin(_ string) (*LoginSession, error) {
	inner, err := we.StartLogin(context.Background(), we.LoginOptions{CredentialsPath: we.CredentialsPath()})
	if err != nil {
		return nil, err
	}
	return &LoginSession{inner: inner}, nil
}

func (l *LoginSession) QR() []string                 { return l.inner.QR() }
func (l *LoginSession) Done() <-chan struct{}        { return l.inner.Done() }
func (l *LoginSession) Err() error                   { return l.inner.Err() }
func (l *LoginSession) ErrorText() string            { return l.inner.ErrorText() }
func (l *LoginSession) Stop()                        { l.inner.Stop() }
func (l *LoginSession) Credentials() *we.Credentials { return l.inner.Credentials() }

// Login is the blocking CLI login flow. It prints the QR code to stdout.
func Login(_ string) error {
	if !isatty.IsTerminal(os.Stdin.Fd()) && !isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return fmt.Errorf("扫码登录需要交互式终端；请在 GUI/TUI 中登录")
	}
	s, err := StartLogin("")
	if err != nil {
		return err
	}
	defer s.Stop()
	last := -1
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	fmt.Fprintln(os.Stderr, "微信读书扫码登录；扫描后自动继续。")
	for {
		if lines := s.QR(); len(lines) > 0 && len(lines) != last {
			last = len(lines)
			fmt.Println(strings.Join(lines, "\n"))
		}
		select {
		case <-s.Done():
			if err := s.Err(); err != nil {
				return err
			}
			return nil
		case <-ticker.C:
		}
	}
}

// Upload writes highlights and private thoughts through the native mobile
// API, keeping the ledger accounting contract used by InkBridge.
func Upload(_, settingsPath string, b *model.Book, records []notes.Record, ledger map[string]any, save func() error) (int, int, int, error) {
	if len(records) == 0 {
		return 0, 0, 0, nil
	}
	creds, err := we.LoadCredentials("")
	if err != nil {
		return 0, 0, len(records), fmt.Errorf("微信读书未登录: %w", err)
	}
	mobile, err := we.NewMobileClient(*creds)
	if err != nil {
		return 0, 0, len(records), err
	}
	mobile.CredentialsPath = we.CredentialsPath()
	session, err := weread.NewSession(settingsPath)
	if err != nil {
		return 0, 0, len(records), err
	}
	chapters, err := session.Chapters(b.BookID)
	if err != nil {
		return 0, 0, len(records), err
	}
	if len(chapters) == 0 {
		return 0, 0, len(records), fmt.Errorf("微信读书章节为空: %s", b.Title)
	}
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
		partial, _ := ann[r.Key].(map[string]any)
		bookmarkDone := partial != nil && partial["bookmark_uploaded"] == true
		if !bookmarkDone {
			if err := mobile.AddBookmark(context.Background(), b.BookID, uid, rng, mark); err != nil {
				failed++
				continue
			}
			if r.Note != "" {
				partial = map[string]any{
					"book_id": b.BookID, "text": r.Text, "range": rng,
					"bookmark_uploaded": true, "review_pending": true,
				}
				ann[r.Key] = partial
				if save != nil {
					_ = save()
				}
			}
		}
		if r.Note != "" {
			if err := mobile.AddReview(context.Background(), b.BookID, r.Note, rng, mark, uid, true); err != nil {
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
	return ok, skipped, failed, nil
}

// Search mirrors the web-reader keyword search used to locate a highlight.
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
	return strings.ReplaceAll(urlQueryEscape(s), "%20", "+")
}

func urlQueryEscape(s string) string {
	var b strings.Builder
	for _, r := range []byte(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '~':
			b.WriteByte(r)
		default:
			fmt.Fprintf(&b, "%%%02X", r)
		}
	}
	return b.String()
}

func intValue(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		var n int
		fmt.Sscan(x, &n)
		return n
	default:
		return 0
	}
}

// BestChapter matches a local chapter title to a WeRead chapter.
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
