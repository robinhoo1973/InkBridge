package weread

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// PublicHighlight is one popular highlight returned by
// /web/book/bestbookmarks. The endpoint is capped at a small top list; it has
// no pagination.
type PublicHighlight struct {
	BookmarkID   string
	ChapterUID   int
	ChapterTitle string
	Range        string
	MarkText     string
	TotalCount   int
}

// PublicReview is a public book review (Kind "review") or a public thought
// attached to a highlight (Kind "thought"). It is read-only and never enters
// the upload path.
type PublicReview struct {
	ReviewID     string
	Kind         string
	ChapterUID   int
	ChapterTitle string
	Range        string
	Abstract     string
	Content      string
	Author       string
	AuthorID     string
	CreateTime   int64
	Likes        int
	Star         int
	Self         bool
}

// SelfVID returns the current account's VID when the session knows it.
func (s *Session) SelfVID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Tokens != nil && s.Tokens.VID != "" {
		return s.Tokens.VID
	}
	return s.Cookies["wr_vid"]
}

// BestBookmarks fetches the book's popular highlights. A book with no public
// data returns an empty list, not an error.
func (s *Session) BestBookmarks(bookID string) ([]PublicHighlight, map[int]string, error) {
	rawURL := s.base() + "/web/book/bestbookmarks?bookId=" + url.QueryEscape(bookID) +
		"&chapterUid=0&synckey=0"
	obj, err := s.RequestJSON(rawURL, nil, s.ReaderURL(bookID, nil), true)
	if err != nil {
		return nil, nil, fmt.Errorf("拉取热门划线失败: %w", err)
	}
	root, _ := obj.(map[string]any)
	if err := publicAPIError(root); err != nil {
		return nil, nil, err
	}
	marks, _ := root["bestBookMarks"].(map[string]any)
	if marks == nil {
		// Some captures flatten the payload.
		marks = root
	}
	chapters := chapterTitles(marks["chapters"])
	rows := asList(marks["items"])
	out := make([]PublicHighlight, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if m == nil {
			continue
		}
		uid := intField(m["chapterUid"])
		id := textField(m["bookmarkId"], m["bookmarkID"])
		rng := textField(m["range"])
		key := id
		if key == "" {
			key = fmt.Sprintf("%d:%s", uid, rng)
		}
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		title := chapters[uid]
		if title == "" {
			title = textField(m["chapterTitle"], m["chapterName"])
		}
		out = append(out, PublicHighlight{
			BookmarkID: id, ChapterUID: uid, ChapterTitle: title,
			Range: rng, MarkText: textField(m["markText"]),
			TotalCount: intField(m["totalCount"]),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ChapterUID != out[j].ChapterUID {
			return out[i].ChapterUID < out[j].ChapterUID
		}
		return rangeStart(out[i].Range) < rangeStart(out[j].Range)
	})
	return out, chapters, nil
}

// PublicReviews fetches public book-level reviews. The web endpoint exposes
// several fixed lists (friends/recommended/latest); all are requested and
// de-duplicated. Self-authored rows are marked so callers can exclude them.
func (s *Session) PublicReviews(bookID string) ([]PublicReview, error) {
	const pageSize = 20
	var out []PublicReview
	seen := map[string]bool{}
	var lastErr error
	found := false
	for _, listType := range []string{"1", "2", "3"} {
		for page := 0; page < 5; page++ {
			query := fmt.Sprintf("/web/review/list?bookId=%s&listType=%s&mine=0&synckey=0&maxIdx=%d&count=%d&listMode=0",
				url.QueryEscape(bookID), listType, page*pageSize, pageSize)
			obj, err := s.RequestJSON(s.base()+query, nil, s.ReaderURL(bookID, nil), true)
			if err != nil {
				lastErr = err
				break
			}
			root, _ := obj.(map[string]any)
			if apiErr := publicAPIError(root); apiErr != nil {
				lastErr = apiErr
				break
			}
			found = true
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
				likes := intField(row.(map[string]any)["likesCount"])
				inner, _ := m["review"].(map[string]any)
				if inner == nil {
					continue
				}
				// The web endpoint nests one review object; the gateway
				// example has reviews[].review.review. Accept both.
				if nested, ok := inner["review"].(map[string]any); ok {
					inner = nested
				}
				id := textField(inner["reviewId"], m["reviewId"])
				if id == "" {
					continue
				}
				if seen[id] {
					continue
				}
				seen[id] = true
				added++
				author, authorID := reviewAuthor(inner)
				out = append(out, PublicReview{
					ReviewID: id, Kind: "review",
					ChapterUID:   intField(inner["chapterUid"]),
					ChapterTitle: textField(inner["chapterTitle"], inner["chapterName"]),
					Range:        textField(inner["range"]),
					Abstract:     textField(inner["abstract"]),
					Content:      textField(inner["content"]),
					Author:       author, AuthorID: authorID,
					CreateTime: int64Field(inner["createTime"]),
					Likes:      likes, Star: intField(inner["star"]),
					Self: sameVID(authorID, s.SelfVID()),
				})
			}
			if added == 0 || len(rows) < pageSize {
				break
			}
		}
	}
	if !found && lastErr != nil {
		return nil, fmt.Errorf("拉取书友书评失败: %w", lastErr)
	}
	return out, nil
}

// ReadReviews fetches public thoughts under the given popular highlights.
// Ranges are grouped by chapter and sent in batches, because the web endpoint
// accepts a reviews[] array and caps each range at 20 results.
func (s *Session) ReadReviews(bookID string, marks []PublicHighlight) ([]PublicReview, error) {
	type chapterBatch struct {
		uid    int
		title  string
		ranges []string
	}
	byChapter := map[int]*chapterBatch{}
	var order []int
	for _, m := range marks {
		if m.ChapterUID == 0 || m.Range == "" {
			continue
		}
		b := byChapter[m.ChapterUID]
		if b == nil {
			b = &chapterBatch{uid: m.ChapterUID, title: m.ChapterTitle}
			byChapter[m.ChapterUID] = b
			order = append(order, m.ChapterUID)
		}
		b.ranges = append(b.ranges, m.Range)
	}
	var out []PublicReview
	var lastErr error
	for _, uid := range order {
		b := byChapter[uid]
		for start := 0; start < len(b.ranges); start += 20 {
			end := start + 20
			if end > len(b.ranges) {
				end = len(b.ranges)
			}
			reqs := make([]any, 0, end-start)
			for _, rng := range b.ranges[start:end] {
				reqs = append(reqs, map[string]any{
					"range": rng, "maxIdx": 0, "count": 20, "synckey": 0,
				})
			}
			body := map[string]any{
				"bookId": bookID, "chapterUid": uid, "reviews": reqs,
			}
			obj, err := s.RequestJSON(s.base()+"/web/book/readreviews", body, s.ReaderURL(bookID, uid), true)
			if err != nil {
				lastErr = err
				continue
			}
			root, _ := obj.(map[string]any)
			if apiErr := publicAPIError(root); apiErr != nil {
				lastErr = apiErr
				continue
			}
			for _, row := range asList(root["reviews"]) {
				rangeRow, _ := row.(map[string]any)
				if rangeRow == nil {
					continue
				}
				rng := textField(rangeRow["range"])
				for _, pageRow := range asList(rangeRow["pageReviews"]) {
					page, _ := pageRow.(map[string]any)
					if page == nil {
						continue
					}
					inner, _ := page["review"].(map[string]any)
					if inner == nil {
						continue
					}
					id := textField(inner["reviewId"], page["reviewId"])
					if id == "" {
						continue
					}
					author, authorID := reviewAuthor(inner)
					out = append(out, PublicReview{
						ReviewID: id, Kind: "thought",
						ChapterUID:   uid,
						ChapterTitle: b.title,
						Range:        textField(inner["range"], rng),
						Abstract:     textField(inner["abstract"]),
						Content:      textField(inner["content"]),
						Author:       author, AuthorID: authorID,
						CreateTime: int64Field(inner["createTime"]),
						Self:       sameVID(authorID, s.SelfVID()),
					})
				}
			}
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, fmt.Errorf("拉取书友想法失败: %w", lastErr)
	}
	return out, nil
}

func publicAPIError(root map[string]any) error {
	if root == nil {
		return nil
	}
	code := errCode(root)
	if code == 0 {
		return nil
	}
	msg := textField(root["errMsg"], root["errmsg"], root["message"])
	if msg == "" {
		msg = "未知错误"
	}
	return fmt.Errorf("微信读书接口错误 %d: %s", code, msg)
}

func reviewAuthor(m map[string]any) (string, string) {
	if a, ok := m["author"].(map[string]any); ok {
		name := textField(a["name"], a["nick"])
		id := idField(a["userVid"])
		if id == "" {
			id = idField(m["userVid"])
		}
		return name, id
	}
	return textField(m["authorName"]), idField(m["userVid"])
}

func idField(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case float32:
		return strconv.FormatInt(int64(x), 10)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case string:
		return strings.TrimSpace(x)
	case jsonNumber:
		return string(x)
	default:
		return ""
	}
}

func sameVID(a, b string) bool {
	return a != "" && b != "" && a == b
}
