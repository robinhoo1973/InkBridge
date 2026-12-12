//go:build e2e

package omni

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// LiveNoteInfo describes one test-created highlight/thought pair.
type LiveNoteInfo struct {
	BookmarkID string `json:"bookmark_id"`
	ReviewID   string `json:"review_id"`
	Range      string `json:"range"`
	MarkText   string `json:"mark_text"`
	Content    string `json:"content"`
	ChapterUID int    `json:"chapter_uid"`
}

func liveInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		var out int
		_, _ = fmt.Sscan(n, &out)
		return out
	default:
		return 0
	}
}

// LiveBookStats returns the cloud highlight/thought counts for one book.
func LiveBookStats(bookID string) (int, int, error) {
	s, err := weread.NewSession("")
	if err != nil {
		return 0, 0, err
	}
	bms, err := s.Bookmarks(bookID)
	if err != nil {
		return 0, 0, err
	}
	rvs, err := s.Reviews(bookID)
	if err != nil {
		return 0, 0, err
	}
	return len(bms), len(rvs), nil
}

// LiveCreateTestNote creates a highlight and a private thought under a text
// range found by search. The caller must delete it with LiveDeleteTestNote.
func LiveCreateTestNote(bookID, content string) (*LiveNoteInfo, error) {
	s, err := weread.NewSession("")
	if err != nil {
		return nil, err
	}
	chapters, err := s.Chapters(bookID)
	if err != nil {
		return nil, err
	}
	var uid int
	var rng, mark string
	for _, ch := range chapters {
		uid = liveInt(ch["chapterUid"])
		if uid == 0 {
			continue
		}
		for _, kw := range []string{"的", "是", "了", "在", "和", "人", "一", "有"} {
			matches := Search(s, bookID, uid, kw)
			if len(matches) == 0 {
				continue
			}
			m := matches[0]
			rng = fmt.Sprint(m["range"])
			mark = fmt.Sprint(m["markText"])
			if rng != "" && mark != "" {
				break
			}
		}
		if rng != "" && mark != "" {
			break
		}
	}
	if rng == "" || mark == "" {
		return nil, fmt.Errorf("no searchable text range in book %s", bookID)
	}
	client, err := mobileClient()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if err := client.AddBookmark(ctx, bookID, uid, rng, mark); err != nil {
		return nil, fmt.Errorf("add bookmark: %w", err)
	}
	info := &LiveNoteInfo{Range: rng, MarkText: mark, ChapterUID: uid}
	for i := 0; i < 20; i++ {
		bms, _ := s.Bookmarks(bookID)
		for _, b := range bms {
			if b.Range == rng {
				info.BookmarkID = b.BookmarkID
				break
			}
		}
		if info.BookmarkID != "" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err := client.AddReview(ctx, bookID, content, rng, mark, uid, true); err != nil {
		_ = LiveDeleteTestNote(bookID, *info)
		return nil, fmt.Errorf("add review: %w", err)
	}
	for i := 0; i < 20; i++ {
		rvs, _ := s.Reviews(bookID)
		for _, r := range rvs {
			if r.Range == rng && strings.TrimSpace(r.Content) == strings.TrimSpace(content) {
				info.ReviewID = r.ReviewID
				break
			}
		}
		if info.ReviewID != "" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if info.BookmarkID == "" || info.ReviewID == "" {
		_ = LiveDeleteTestNote(bookID, *info)
		return nil, fmt.Errorf("created note did not become readable (bookmark=%q review=%q)", info.BookmarkID, info.ReviewID)
	}
	return info, nil
}

// LiveNoteCycle creates, edits, deletes and verifies one test note. Cleanup
// runs even when an intermediate step fails; the returned counts must match
// the pre-state or the caller must treat the fixture as unrestored.
func LiveNoteCycle(bookID, content string) (preB, preR, postB, postR int, err error) {
	preB, preR, err = LiveBookStats(bookID)
	if err != nil {
		return
	}
	var info *LiveNoteInfo
	defer func() {
		if info != nil {
			_ = LiveDeleteTestNote(bookID, *info)
		}
	}()
	info, err = LiveCreateTestNote(bookID, content)
	if err != nil {
		return
	}
	if err = LiveEditTestNote(info.ReviewID, content+"_edited"); err != nil {
		return
	}
	if err = LiveDeleteTestNote(bookID, *info); err != nil {
		return
	}
	info = nil
	postB, postR, err = LiveBookStats(bookID)
	if err == nil && (postB != preB || postR != preR) {
		err = fmt.Errorf("book %s was not restored: before=%d/%d after=%d/%d", bookID, preB, preR, postB, postR)
	}
	return
}

// LiveEditTestNote edits the private thought body.
func LiveEditTestNote(reviewID, content string) error {
	client, err := mobileClient()
	if err != nil {
		return err
	}
	return editReview(context.Background(), client, reviewID, content)
}

// LiveDeleteTestNote removes the test review and its test bookmark.
func LiveDeleteTestNote(bookID string, info LiveNoteInfo) error {
	client, err := mobileClient()
	if err != nil {
		return err
	}
	ctx := context.Background()
	var first error
	if info.ReviewID != "" {
		if err := deleteReview(ctx, client, info.ReviewID); err != nil {
			first = err
		}
	}
	if info.BookmarkID != "" {
		if err := mobilePost(ctx, client, "/book/removeBookmark", map[string]any{"bookmarkIds": []string{info.BookmarkID}}); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// LiveListNotes returns reviews whose content contains marker.
func LiveListNotes(bookID, marker string) ([]LiveNoteInfo, error) {
	s, err := weread.NewSession("")
	if err != nil {
		return nil, err
	}
	rvs, err := s.Reviews(bookID)
	if err != nil {
		return nil, err
	}
	bms, err := s.Bookmarks(bookID)
	if err != nil {
		return nil, err
	}
	bookmarkByRange := make(map[string]string, len(bms))
	for _, b := range bms {
		if b.Range != "" && b.BookmarkID != "" {
			bookmarkByRange[b.Range] = b.BookmarkID
		}
	}
	var out []LiveNoteInfo
	for _, r := range rvs {
		if marker == "" || strings.Contains(r.Content, marker) {
			out = append(out, LiveNoteInfo{
				BookmarkID: bookmarkByRange[r.Range],
				ReviewID:   r.ReviewID,
				Range:      r.Range,
				Content:    r.Content,
				ChapterUID: r.ChapterUID,
			})
		}
	}
	return out, nil
}
