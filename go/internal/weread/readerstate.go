package weread

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	readerPSVTS = regexp.MustCompile(`"psvts"\s*:\s*"([^"]+)"`)
	readerPCLTS = regexp.MustCompile(`"pclts"\s*:\s*"?(-?\d+)"?`)
	readerToken = regexp.MustCompile(`"token"\s*:\s*"([^"]+)"`)
)

// ReaderProgressState opens the web reader for bookID and extracts the
// per-session values required by POST /web/book/read. The reader page embeds
// them in a state object; values go stale, so they must be fetched right
// before a write rather than cached.
func (s *Session) ReaderProgressState(bookID string, chapterUID int) (ProgressWriteState, error) {
	id := strings.TrimSpace(bookID)
	if id == "" {
		return ProgressWriteState{}, fmt.Errorf("书籍 ID 为空")
	}
	var chapter any
	if chapterUID > 0 {
		chapter = chapterUID
	}
	url := s.ReaderURL(id, chapter)
	page, err := s.RequestText(url, url, true)
	if err != nil {
		return ProgressWriteState{}, fmt.Errorf("打开微信读书阅读页失败: %w", err)
	}
	ps := readerPSVTS.FindStringSubmatch(page)
	if ps == nil || strings.TrimSpace(ps[1]) == "" {
		return ProgressWriteState{}, fmt.Errorf("阅读页缺少 psvts，无法更新进度")
	}
	state := ProgressWriteState{PSVTS: ps[1]}
	if m := readerPCLTS.FindStringSubmatch(page); m != nil {
		state.PCLTS = m[1]
	}
	if m := readerToken.FindStringSubmatch(page); m != nil {
		state.Token = m[1]
	}
	if state.Token == "" {
		state.Token = DefaultReaderToken
	}
	return state, nil
}
