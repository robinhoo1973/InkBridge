package annotations

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// PublicFetcher is the read-only public WeRead surface. Implementations must
// never use the current account's personal notebook endpoints for this data.
type PublicFetcher interface {
	BestBookmarks(bookID string) ([]weread.PublicHighlight, map[int]string, error)
	PublicReviews(bookID string) ([]weread.PublicReview, error)
	ReadReviews(bookID string, marks []weread.PublicHighlight) ([]weread.PublicReview, error)
}

// PullPublic fetches popular highlights, public thoughts under those
// highlights, and public book reviews. It excludes the current account's own
// rows. Partial failures keep whatever was fetched; the returned error is a
// warning the caller can show without discarding valid data.
func PullPublic(src PublicFetcher, bookID string) ([]model.Annotation, error) {
	var errs []error
	marks, chapters, err := src.BestBookmarks(bookID)
	if err != nil {
		errs = append(errs, err)
	}

	out := make([]model.Annotation, 0, len(marks))
	markText := map[string]string{}
	for _, m := range marks {
		title := strings.TrimSpace(m.ChapterTitle)
		if title == "" {
			title = chapters[m.ChapterUID]
		}
		key := publicKey(bookID, "best", m.BookmarkID, fmt.Sprintf("%d:%s", m.ChapterUID, m.Range))
		out = append(out, model.Annotation{
			Key: key, BookID: bookID, Source: "weread", Kind: "highlight",
			ChapterUID: m.ChapterUID, ChapterTitle: title, Range: m.Range,
			Text: m.MarkText, Visibility: "public", IsMine: false,
			SourceKind: "bestbookmark", Users: m.TotalCount,
		})
		markText[fmt.Sprintf("%d:%s", m.ChapterUID, m.Range)] = m.MarkText
	}

	thoughts, err := src.ReadReviews(bookID, marks)
	if err != nil {
		errs = append(errs, err)
	}
	reviews, err := src.PublicReviews(bookID)
	if err != nil {
		errs = append(errs, err)
	}

	seen := map[string]bool{}
	addReview := func(r weread.PublicReview, kind string) {
		if r.Self || (r.Content == "" && r.Abstract == "") {
			return
		}
		dedup := r.ReviewID
		if dedup == "" {
			dedup = fmt.Sprintf("%d:%s:%s", r.ChapterUID, r.Range, r.Content)
		}
		if seen[dedup] {
			return
		}
		seen[dedup] = true
		title := r.ChapterTitle
		if title == "" {
			title = chapters[r.ChapterUID]
		}
		text := r.Abstract
		if text == "" {
			text = markText[fmt.Sprintf("%d:%s", r.ChapterUID, r.Range)]
		}
		noteKind := "note"
		sourceKind := "thought"
		if kind == "review" {
			noteKind = "review"
			sourceKind = "review"
		}
		out = append(out, model.Annotation{
			Key: publicKey(bookID, sourceKind, r.ReviewID,
				fmt.Sprintf("%d:%s:%s", r.ChapterUID, r.Range, r.Content)),
			BookID: bookID, Source: "weread", Kind: noteKind,
			ChapterUID: r.ChapterUID, ChapterTitle: title,
			Range: r.Range, Text: text, Note: r.Content,
			CreatedAt: r.CreateTime, Visibility: "public", IsMine: false,
			Author: r.Author, AuthorID: r.AuthorID, SourceKind: sourceKind,
			Likes: r.Likes, Star: r.Star,
		})
	}
	for _, r := range thoughts {
		addReview(r, "thought")
	}
	for _, r := range reviews {
		addReview(r, "review")
	}

	kindOrder := map[string]int{"bestbookmark": 0, "thought": 1, "review": 2}
	sort.SliceStable(out, func(i, j int) bool {
		if kindOrder[out[i].SourceKind] != kindOrder[out[j].SourceKind] {
			return kindOrder[out[i].SourceKind] < kindOrder[out[j].SourceKind]
		}
		if out[i].ChapterUID != out[j].ChapterUID {
			return out[i].ChapterUID < out[j].ChapterUID
		}
		if out[i].Range != out[j].Range {
			return out[i].Range < out[j].Range
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	if len(errs) > 0 {
		return out, fmt.Errorf("部分书友内容拉取失败: %w", errors.Join(errs...))
	}
	return out, nil
}

func publicKey(bookID, kind, id, fallback string) string {
	if strings.TrimSpace(id) != "" {
		return "pub:" + bookID + ":" + kind + ":" + id
	}
	sum := sha1.Sum([]byte(bookID + "\x00" + kind + "\x00" + fallback))
	return "pub:" + bookID + ":" + kind + ":" + hex.EncodeToString(sum[:8])
}

// PublicPath returns the separate public-notes cache path.
func PublicPath(stateDir, bookID string) string {
	return filepath.Join(stateDir, "annotations", bookID+"-public.json")
}

// PublicCached reports whether a public-notes pull has completed at least once.
// An empty cache file still counts: a book may genuinely have zero public
// highlights, and that must not put it back into every sync plan.
func PublicCached(stateDir, bookID string) bool {
	info, err := os.Stat(PublicPath(stateDir, bookID))
	return err == nil && !info.IsDir()
}

// SavePublic writes the public cache atomically.
func SavePublic(stateDir, bookID string, anns []model.Annotation) error {
	payload := map[string]any{
		"schema_version": 1,
		"book_id":        bookID,
		"fetched_at":     time.Now().Unix(),
		"visibility":     "public",
		"annotations":    anns,
	}
	return state.Save(PublicPath(stateDir, bookID), payload)
}

// LoadPublic reads the public cache; a missing or corrupt file returns empty.
func LoadPublic(stateDir, bookID string) ([]model.Annotation, error) {
	var payload struct {
		Annotations []model.Annotation `json:"annotations"`
	}
	data, err := os.ReadFile(PublicPath(stateDir, bookID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("书友笔记缓存损坏: %w", err)
	}
	return payload.Annotations, nil
}

// ExportPublic writes a read-only Markdown/JSON copy of public content. It is
// deliberately separate from weread-notes.* so it can never be treated as the
// current account's upload source.
func ExportPublic(notesDir string, b *model.Book, anns []model.Annotation) (string, error) {
	dir := filepath.Join(notesDir, b.BookID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	public := make([]model.Annotation, 0, len(anns))
	for _, a := range anns {
		if a.IsPublic() {
			public = append(public, a)
		}
	}
	payload := map[string]any{
		"book_id": b.BookID, "title": b.Title, "author": b.Author,
		"source": "weread-public", "visibility": "public",
		"read_only": true, "annotations": public,
	}
	if err := state.Save(filepath.Join(dir, "weread-public-notes.json"), payload); err != nil {
		return "", err
	}
	var md strings.Builder
	fmt.Fprintf(&md, "# %s · 书友公开内容\n\n作者：%s\n来源：微信读书公开书评、热门划线与公开想法\n仅只读，不属于当前账号笔记，不会上传。\n\n", b.Title, b.Author)
	lastKey := ""
	for i, a := range public {
		key := a.SourceKind + "\x00" + a.ChapterTitle
		if key != lastKey {
			title := strings.TrimSpace(a.ChapterTitle)
			if title == "" {
				title = "书友公开内容"
			}
			fmt.Fprintf(&md, "## %s\n\n", title)
			lastKey = key
		}
		fmt.Fprintf(&md, "%d. %s", i+1, a.OwnerLabel())
		if a.Users > 0 {
			fmt.Fprintf(&md, "（%d 人划线）", a.Users)
		}
		if a.Likes > 0 {
			fmt.Fprintf(&md, "（%d 赞）", a.Likes)
		}
		fmt.Fprint(&md, "\n")
		if a.Text != "" {
			fmt.Fprintf(&md, "   > %s\n", a.Text)
		}
		if a.Note != "" {
			fmt.Fprintf(&md, "   %s\n", a.Note)
		}
		fmt.Fprint(&md, "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "weread-public-notes.md"), []byte(md.String()), 0o644); err != nil {
		return "", err
	}
	return dir, nil
}

// Uploadable filters a mixed annotation list down to rows that may be written
// back to the current account.
func Uploadable(anns []model.Annotation) []model.Annotation {
	out := make([]model.Annotation, 0, len(anns))
	for _, a := range anns {
		if a.Uploadable() {
			out = append(out, a)
		}
	}
	return out
}
