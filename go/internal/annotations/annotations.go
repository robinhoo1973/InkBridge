// Package annotations pulls WeRead highlights and private thoughts into a
// local, read-only cache. It never edits the EPUB or uploads anything.
package annotations

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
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

// Fetcher is the read-only WeRead surface needed by Pull.
type Fetcher interface {
	Bookmarks(bookID string) ([]weread.Bookmark, error)
	Reviews(bookID string) ([]weread.Review, error)
}

// Pull fetches and de-duplicates the current cloud notes. It does not use the
// synckey delta: the first implementation takes a full snapshot so a corrupt
// cursor cannot hide notes.
func Pull(src Fetcher, bookID string) ([]model.Annotation, error) {
	bookmarks, err := src.Bookmarks(bookID)
	if err != nil {
		return nil, fmt.Errorf("拉取微信读书划线失败: %w", err)
	}
	reviews, err := src.Reviews(bookID)
	if err != nil {
		return nil, fmt.Errorf("拉取微信读书想法失败: %w", err)
	}

	byKey := map[string]*model.Annotation{}
	order := make([]string, 0, len(bookmarks)+len(reviews))
	for _, b := range bookmarks {
		key := noteKey(bookID, b.ChapterUID, b.Range, b.MarkText)
		if key == "" {
			continue
		}
		if _, ok := byKey[key]; ok {
			continue
		}
		byKey[key] = &model.Annotation{
			Key: key, BookID: bookID, Source: "weread", Kind: "highlight",
			RemoteID: b.BookmarkID, ChapterUID: b.ChapterUID,
			ChapterTitle: b.ChapterTitle, Range: b.Range,
			Text: b.MarkText, CreatedAt: b.CreateTime, IsMine: true, Visibility: "mine",
		}
		order = append(order, key)
	}
	for _, r := range reviews {
		key := noteKey(bookID, r.ChapterUID, r.Range, r.Abstract)
		if key == "" {
			key = noteKey(bookID, r.ChapterUID, "", r.Content)
		}
		if key == "" {
			continue
		}
		if a := byKey[key]; a != nil {
			if r.Content != "" {
				a.Note = r.Content
				a.Kind = "note"
			}
			if r.Abstract != "" && a.Text == "" {
				a.Text = r.Abstract
			}
			if a.RemoteID == "" {
				a.RemoteID = r.ReviewID
			}
			continue
		}
		title := r.ChapterTitle
		byKey[key] = &model.Annotation{
			Key: key, BookID: bookID, Source: "weread", Kind: "note",
			RemoteID: r.ReviewID, ChapterUID: r.ChapterUID,
			ChapterTitle: title, Range: r.Range,
			Text: r.Abstract, Note: r.Content, CreatedAt: r.CreateTime, IsMine: true, Visibility: "mine",
		}
		order = append(order, key)
	}

	out := make([]model.Annotation, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ChapterUID != out[j].ChapterUID {
			return out[i].ChapterUID < out[j].ChapterUID
		}
		if out[i].Range != out[j].Range {
			return out[i].Range < out[j].Range
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out, nil
}

func noteKey(bookID string, chapterUID int, rng, text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if rng == "" && text == "" {
		return ""
	}
	if rng != "" {
		return fmt.Sprintf("w:%s:%d:%s", bookID, chapterUID, rng)
	}
	sum := sha1.Sum([]byte(bookID + "\x00" + fmt.Sprint(chapterUID) + "\x00" + text))
	return "w:" + bookID + ":" + hex.EncodeToString(sum[:8])
}

// Path returns the per-book annotation cache path.
func Path(stateDir, bookID string) string {
	return filepath.Join(stateDir, "annotations", bookID+".json")
}

// Save writes the cache atomically. The payload carries a schema version so
// future migrations can reject unknown data instead of guessing.
func Save(stateDir, bookID string, anns []model.Annotation) error {
	payload := map[string]any{
		"schema_version": 1,
		"book_id":        bookID,
		"fetched_at":     time.Now().Unix(),
		"annotations":    anns,
	}
	return state.Save(Path(stateDir, bookID), payload)
}

// Export writes Markdown and JSON copies next to the Kindle notes export. It
// never touches kindle-notes.*.
func Export(notesDir string, b *model.Book, anns []model.Annotation) (string, error) {
	dir := filepath.Join(notesDir, b.BookID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	payload := map[string]any{
		"book_id": b.BookID, "title": b.Title, "author": b.Author,
		"source": "weread", "annotations": anns,
	}
	if err := state.Save(filepath.Join(dir, "weread-notes.json"), payload); err != nil {
		return "", err
	}
	var md strings.Builder
	fmt.Fprintf(&md, "# %s\n\n作者：%s\n来源：微信读书\n\n", b.Title, b.Author)
	lastChapter := ""
	for i, a := range anns {
		chapter := strings.TrimSpace(a.ChapterTitle)
		if chapter == "" {
			chapter = "未分章"
		}
		if chapter != lastChapter {
			fmt.Fprintf(&md, "## %s\n\n", chapter)
			lastChapter = chapter
		}
		fmt.Fprintf(&md, "%d. ", i+1)
		if a.Text != "" {
			fmt.Fprintf(&md, "> %s\n\n", a.Text)
		}
		if a.Note != "" {
			fmt.Fprintf(&md, "   批注：%s\n\n", a.Note)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "weread-notes.md"), []byte(md.String()), 0o644); err != nil {
		return "", err
	}
	return dir, nil
}

// Load reads the cache; a missing or corrupt file returns an empty list.
func Load(stateDir, bookID string) ([]model.Annotation, error) {
	var payload struct {
		Annotations []model.Annotation `json:"annotations"`
	}
	data, err := os.ReadFile(Path(stateDir, bookID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("笔记缓存损坏: %w", err)
	}
	return payload.Annotations, nil
}
