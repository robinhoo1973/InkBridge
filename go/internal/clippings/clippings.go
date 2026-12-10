package clippings

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
)

type Clipping = model.Clipping

var (
	separatorRE = regexp.MustCompile(`(?m)^={10,}[ \t]*$`)
	headerRE    = regexp.MustCompile(`^(.*)\(([^()]*)\)[ \t]*$`)
	typeREs     = []struct {
		kind string
		re   *regexp.Regexp
	}{
		{"highlight", regexp.MustCompile(`(?i)(your highlight|的?标注|标注)`)},
		{"note", regexp.MustCompile(`(?i)(your note|的?笔记|笔记)`)},
		{"bookmark", regexp.MustCompile(`(?i)(your bookmark|的?书签|书签)`)},
	}
	locREs = []*regexp.Regexp{
		regexp.MustCompile(`(?i)Location\s+(\d+)(?:\s*-\s*(\d+))?`),
		regexp.MustCompile(`位置\s*#?\s*(\d+)(?:\s*-\s*(\d+))?`),
		regexp.MustCompile(`(?i)\bon page\s+#?(\d+)(?:\s*-\s*(\d+))?`),
		regexp.MustCompile(`第\s*(\d+)(?:\s*-\s*(\d+))?\s*页`),
	}
	addedRE = regexp.MustCompile(`(?i)(Added on .+|添加于 .+|添加时间[:：].+)$`)
)

// ParseMeta mirrors parse_meta.
func ParseMeta(meta string) (kind string, loc, locEnd *int, added string) {
	kind = "highlight"
	for _, t := range typeREs {
		if t.re.MatchString(meta) {
			kind = t.kind
			break
		}
	}
	for _, re := range locREs {
		m := re.FindStringSubmatch(meta)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		loc = &n
		locEnd = &n
		if m[2] != "" {
			end, _ := strconv.Atoi(m[2])
			locEnd = &end
		}
		break
	}
	if m := addedRE.FindStringSubmatch(meta); m != nil {
		added = strings.TrimSpace(m[1])
	}
	return kind, loc, locEnd, added
}

// ReadFile mirrors read_clippings.
func ReadFile(path string) ([]*Clipping, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(raw), string(rune(0xFEFF)))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	chunks := separatorRE.Split(text, -1)
	out := make([]*Clipping, 0, len(chunks))
	for _, chunk := range chunks {
		lines := strings.Split(strings.Trim(chunk, "\n"), "\n")
		if len(lines) < 2 {
			continue
		}
		header := strings.TrimSpace(lines[0])
		if header == "" {
			continue
		}
		metaIdx := -1
		for i, line := range lines {
			if strings.HasPrefix(line, "- ") {
				metaIdx = i
				break
			}
		}
		if metaIdx < 0 {
			continue
		}
		clipTitle, clipAuthor := header, ""
		if m := headerRE.FindStringSubmatch(header); m != nil {
			clipTitle = strings.TrimSpace(m[1])
			clipAuthor = strings.TrimSpace(m[2])
		}
		kind, loc, locEnd, added := ParseMeta(lines[metaIdx])
		body := strings.Trim(strings.Join(lines[metaIdx+1:], "\n"), "\n")
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		out = append(out, &Clipping{
			ClipTitle: clipTitle, ClipAuthor: clipAuthor, Kind: kind,
			Location: loc, LocationEnd: locEnd, Text: body, Added: added,
		})
	}
	return out, nil
}

// Group is an ordered bucket in My Clippings order.
type Group struct {
	Title  string
	Author string
	Items  []*Clipping
}

// GroupAndPair mirrors group_and_pair.
func GroupAndPair(clippings []*Clipping) []Group {
	groups := []Group{}
	index := map[[2]string]int{}
	for _, c := range clippings {
		key := [2]string{c.ClipTitle, c.ClipAuthor}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, Group{Title: c.ClipTitle, Author: c.ClipAuthor})
		}
		groups[i].Items = append(groups[i].Items, c)
	}
	for gi := range groups {
		var lastHighlight *Clipping
		var highlights []*Clipping
		for _, c := range groups[gi].Items {
			if c.Kind == "highlight" {
				lastHighlight = c
				highlights = append(highlights, c)
				continue
			}
			if c.Kind != "note" || lastHighlight == nil {
				continue
			}
			target := (*Clipping)(nil)
			if c.Location != nil {
				for i := len(highlights) - 1; i >= 0; i-- {
					h := highlights[i]
					if h.Location == nil {
						continue
					}
					start := *h.Location
					end := start
					if h.LocationEnd != nil {
						end = *h.LocationEnd
					}
					if start <= *c.Location && *c.Location <= end {
						target = h
						break
					}
				}
			}
			if target == nil {
				target = lastHighlight
			}
			target.Note = strings.TrimSpace(target.Note + "\n" + c.Text)
			c.Kind = "consumed-note"
		}
		filtered := groups[gi].Items[:0]
		for _, c := range groups[gi].Items {
			if c.Kind != "consumed-note" {
				filtered = append(filtered, c)
			}
		}
		groups[gi].Items = filtered
	}
	return groups
}

// MatchGroupToBook mirrors match_group_to_book.
func MatchGroupToBook(books []*model.Book, clipTitle, clipAuthor string) *model.Book {
	ct := util.NormTitle(clipTitle)
	ca := util.NormTitle(clipAuthor)
	var exact, prefixed []*model.Book
	ctRunes := []rune(ct)
	for _, b := range books {
		bt := util.NormTitle(b.Title)
		if bt == "" {
			continue
		}
		if ct == bt {
			exact = append(exact, b)
		} else if strings.HasPrefix(ct, bt) {
			prefixed = append(prefixed, b)
		}
	}
	for _, pool := range [][]*model.Book{exact, prefixed} {
		if len(pool) == 0 {
			continue
		}
		if ca != "" {
			for _, b := range pool {
				if util.NormTitle(b.Author) == ca {
					return b
				}
			}
		}
		var longest *model.Book
		longestLen := -1
		for _, b := range pool {
			n := utf8.RuneCountInString(util.NormTitle(b.Title))
			if n > longestLen {
				longestLen = n
				longest = b
			}
		}
		return longest
	}
	// Only the no-exact/no-prefix fallback needs the expensive similarity
	// ratio; compute it after the cheap pools have been exhausted.
	var best *model.Book
	bestScore := -1.0
	for _, b := range books {
		bt := util.NormTitle(b.Title)
		if bt == "" {
			continue
		}
		score := SequenceRatio(ctRunes, []rune(bt))
		if score > bestScore {
			bestScore = score
			best = b
		}
	}
	if best != nil && bestScore >= 0.92 {
		return best
	}
	return nil
}

type matchBlock struct {
	a, b, size int
}

// SequenceRatio mirrors difflib.SequenceMatcher(None, a, b).ratio() for
// non-junk rune sequences, including autojunk for long inputs.
func SequenceRatio(a, b []rune) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	matches := 0
	for _, block := range matchingBlocks(a, b) {
		matches += block.size
	}
	return 2.0 * float64(matches) / float64(len(a)+len(b))
}

func matchingBlocks(a, b []rune) []matchBlock {
	b2j := map[rune][]int{}
	for j, ch := range b {
		b2j[ch] = append(b2j[ch], j)
	}
	if len(b) >= 200 {
		limit := len(b)/100 + 1
		for ch, idxs := range b2j {
			if len(idxs) > limit {
				delete(b2j, ch)
			}
		}
	}
	type region struct{ alo, ahi, blo, bhi int }
	queue := []region{{0, len(a), 0, len(b)}}
	var blocks []matchBlock
	for len(queue) > 0 {
		r := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		i, j, k := longestMatch(a, b, b2j, r.alo, r.ahi, r.blo, r.bhi)
		if k == 0 {
			continue
		}
		blocks = append(blocks, matchBlock{i, j, k})
		if r.alo < i && r.blo < j {
			queue = append(queue, region{r.alo, i, r.blo, j})
		}
		if i+k < r.ahi && j+k < r.bhi {
			queue = append(queue, region{i + k, r.ahi, j + k, r.bhi})
		}
	}
	sort.Slice(blocks, func(i, j int) bool {
		if blocks[i].a != blocks[j].a {
			return blocks[i].a < blocks[j].a
		}
		return blocks[i].b < blocks[j].b
	})
	merged := blocks[:0]
	for _, bl := range blocks {
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			if last.a+last.size == bl.a && last.b+last.size == bl.b {
				last.size += bl.size
				continue
			}
		}
		merged = append(merged, bl)
	}
	return merged
}

func longestMatch(a, b []rune, b2j map[rune][]int, alo, ahi, blo, bhi int) (int, int, int) {
	besti, bestj, bestsize := alo, blo, 0
	j2len := map[int]int{}
	for i := alo; i < ahi; i++ {
		newj2len := map[int]int{}
		for _, j := range b2j[a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	// difflib extends the best junk-free match through popular non-junk
	// elements on both ends; there is no junk predicate in the default
	// SequenceMatcher, so only the equal-element extension applies.
	for besti > alo && bestj > blo && a[besti-1] == b[bestj-1] {
		besti--
		bestj--
		bestsize++
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi && a[besti+bestsize] == b[bestj+bestsize] {
		bestsize++
	}
	return besti, bestj, bestsize
}
