package weread

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Bookmark is one WeRead highlight returned by /web/book/bookmarklist.
type Bookmark struct {
	BookmarkID   string
	ChapterUID   int
	ChapterTitle string
	Range        string
	MarkText     string
	CreateTime   int64
	ColorStyle   int
}

// Review is one private/public thought returned by /web/review/list.
type Review struct {
	ReviewID     string
	ChapterUID   int
	ChapterTitle string
	Range        string
	Abstract     string
	Content      string
	CreateTime   int64
}

// Bookmarks fetches the current highlight list for a book. The web endpoint
// returns the whole list; no synckey delta is used for the first pull.
func (s *Session) Bookmarks(bookID string) ([]Bookmark, error) {
	rawURL := s.base() + "/web/book/bookmarklist?bookId=" + url.QueryEscape(bookID)
	obj, err := s.RequestJSON(rawURL, nil, s.ReaderURL(bookID, nil), true)
	if err != nil {
		return nil, err
	}
	root, ok := obj.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("bookmark response is not an object")
	}
	if err := publicAPIError(root); err != nil {
		return nil, err
	}
	chapters := chapterTitles(root["chapters"])
	rows := asList(root["updated"])
	out := make([]Bookmark, 0, len(rows))
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if m == nil {
			continue
		}
		uid := intField(m["chapterUid"])
		title := chapterTitlesFromMap(chapters, uid)
		if title == "" {
			title = textField(m["chapterTitle"], m["chapterName"])
		}
		out = append(out, Bookmark{
			BookmarkID:   textField(m["bookmarkId"], m["bookmarkID"]),
			ChapterUID:   uid,
			ChapterTitle: title,
			Range:        textField(m["range"]),
			MarkText:     textField(m["markText"]),
			CreateTime:   int64Field(m["createTime"]),
			ColorStyle:   intField(m["colorStyle"]),
		})
	}
	return out, nil
}

// Reviews fetches private thoughts. The web API returns reviews wrapped in a
// "review" object; both shapes are accepted for fixture compatibility.
func (s *Session) Reviews(bookID string) ([]Review, error) {
	const pageSize = 100
	var out []Review
	seen := map[string]bool{}
	for page := 0; page < 20; page++ {
		query := fmt.Sprintf("/web/review/list?bookId=%s&listType=11&mine=1&synckey=0&maxIdx=%d&count=%d&listMode=0",
			url.QueryEscape(bookID), len(out), pageSize)
		obj, err := s.RequestJSON(s.base()+query, nil, s.ReaderURL(bookID, nil), true)
		if err != nil {
			return nil, err
		}
		root, ok := obj.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("review response is not an object")
		}
		if err := publicAPIError(root); err != nil {
			return nil, err
		}
		rows := asList(root["reviews"])
		if len(rows) == 0 {
			break
		}
		added := 0
		for _, row := range rows {
			m, _ := row.(map[string]any)
			if m == nil {
				continue
			}
			// Normal shape: {"review": {...}}. Some captures flatten it.
			if nested, ok := m["review"].(map[string]any); ok {
				m = nested
			}
			id := textField(m["reviewId"], m["reviewID"])
			key := id
			if key == "" {
				key = fmt.Sprintf("%d:%s:%s", intField(m["chapterUid"]), textField(m["range"]), textField(m["content"]))
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			added++
			out = append(out, Review{
				ReviewID:     id,
				ChapterUID:   intField(m["chapterUid"]),
				ChapterTitle: textField(m["chapterName"], m["chapterTitle"]),
				Range:        textField(m["range"]),
				Abstract:     textField(m["abstract"]),
				Content:      textField(m["content"]),
				CreateTime:   int64Field(m["createTime"]),
			})
		}
		if added == 0 || len(rows) < pageSize {
			break
		}
		if total := intField(root["totalCount"]); total > 0 && len(out) >= total {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ChapterUID != out[j].ChapterUID {
			return out[i].ChapterUID < out[j].ChapterUID
		}
		if out[i].Range != out[j].Range {
			return rangeStart(out[i].Range) < rangeStart(out[j].Range)
		}
		return out[i].CreateTime < out[j].CreateTime
	})
	return out, nil
}

func asList(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

func chapterTitles(v any) map[int]string {
	out := map[int]string{}
	for _, row := range asList(v) {
		m, _ := row.(map[string]any)
		if m == nil {
			continue
		}
		uid := intField(m["chapterUid"])
		if uid != 0 {
			out[uid] = textField(m["title"], m["chapterTitle"])
		}
	}
	return out
}

func chapterTitlesFromMap(m map[int]string, uid int) string {
	return m[uid]
}

func textField(values ...any) string {
	for _, v := range values {
		switch x := v.(type) {
		case string:
			if strings.TrimSpace(x) != "" {
				return x
			}
		case fmt.Stringer:
			if s := strings.TrimSpace(x.String()); s != "" {
				return s
			}
		}
	}
	return ""
}

func intField(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case float32:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case jsonNumber:
		n, _ := strconv.Atoi(string(x))
		return n
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

func int64Field(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case jsonNumber:
		n, _ := strconv.ParseInt(string(x), 10, 64)
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	}
	return 0
}

// jsonNumber avoids importing encoding/json just for its Number type in the
// field helpers.
type jsonNumber string

func rangeStart(rng string) int {
	part := strings.SplitN(rng, "-", 2)[0]
	n, _ := strconv.Atoi(strings.TrimSpace(part))
	return n
}
