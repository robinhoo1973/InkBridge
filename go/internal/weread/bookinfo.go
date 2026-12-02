package weread

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

var introBreakTag = regexp.MustCompile(`(?i)</p\s*>|<br\s*/?>|</div\s*>|</li\s*>`)
var introTag = regexp.MustCompile(`(?s)<[^>]*>`)

// FetchBookInfo reads the read-only WeRead catalog page for one book. It is
// the only network request made by the detail page; notes remain cache-only.
func FetchBookInfo(s *Session, bookID string) (*model.BookInfo, error) {
	id := strings.TrimSpace(bookID)
	if id == "" {
		return nil, fmt.Errorf("书籍 ID 为空")
	}
	if s == nil {
		return nil, fmt.Errorf("微信读书未登录")
	}
	rawURL := s.base() + "/web/book/info?bookId=" + url.QueryEscape(id)
	obj, err := s.RequestJSON(rawURL, nil, s.base()+"/", true)
	if err != nil {
		return nil, err
	}
	root, ok := obj.(map[string]any)
	if !ok || root == nil {
		return nil, fmt.Errorf("微信读书书籍信息格式错误")
	}
	if err := publicAPIError(root); err != nil {
		return nil, err
	}
	if data, ok := root["data"].(map[string]any); ok {
		root = data
	}
	info := &model.BookInfo{
		BookID:      id,
		Title:       textField(root["title"]),
		Author:      textField(root["author"]),
		Translator:  textField(root["translator"]),
		Intro:       cleanBookIntro(textField(root["intro"], root["description"])),
		Category:    textField(root["category"]),
		Publisher:   textField(root["publisher"]),
		PublishTime: textField(root["publishTime"], root["publish_time"]),
		ISBN:        textField(root["isbn"]),
		WordCount:   intField(root["wordCount"]),
		Rating:      normalizeRating(ratingField(root)),
		RatingCount: intFieldAny(root["newRatingCount"], root["ratingCount"]),
	}
	if info.Title == "" && info.Author == "" && info.Intro == "" &&
		info.Category == "" && info.Publisher == "" && info.Rating == 0 {
		return nil, fmt.Errorf("微信读书书籍信息为空")
	}
	return info, nil
}

func intFieldAny(values ...any) int {
	for _, v := range values {
		if n := intField(v); n != 0 {
			return n
		}
	}
	return 0
}

func floatField(values ...any) float64 {
	for _, v := range values {
		switch x := v.(type) {
		case float64:
			if x != 0 {
				return x
			}
		case float32:
			if x != 0 {
				return float64(x)
			}
		case int:
			if x != 0 {
				return float64(x)
			}
		case int64:
			if x != 0 {
				return float64(x)
			}
		case jsonNumber:
			if n, err := strconv.ParseFloat(string(x), 64); err == nil && n != 0 {
				return n
			}
		case string:
			if s := strings.TrimSpace(x); s != "" {
				if n, err := strconv.ParseFloat(s, 64); err == nil && n != 0 {
					return n
				}
			}
		}
	}
	return 0
}

// normalizeRating accepts the documented 0-100 score and the older 0-1000
// representation. Values outside that range are treated as unavailable.
func ratingField(root map[string]any) float64 {
	// /web/book/info newRating is returned in tenths of a percent (797=79.7).
	// The older rating field is already a 0-100 percentage.
	if v, ok := root["newRating"]; ok {
		return floatField(v) / 10
	}
	return floatField(root["rating"])
}

func normalizeRating(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v < 0 || v > 100 {
		return 0
	}
	return v
}

func cleanBookIntro(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = introBreakTag.ReplaceAllString(s, "\n")
	s = introTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" && (len(lines) == 0 || lines[len(lines)-1] == "") {
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
