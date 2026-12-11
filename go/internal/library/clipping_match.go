package library

import (
	"strings"
	"unicode/utf8"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
	"github.com/robinhoo1973/go-kindle/clippings"
)

type normalizedBook struct {
	book   *model.Book
	title  string
	author string
}

type normalizedCatalog []normalizedBook

func normalizeCatalog(books []*model.Book) normalizedCatalog {
	out := make(normalizedCatalog, 0, len(books))
	for _, b := range books {
		title := util.NormTitle(b.Title)
		if title == "" {
			continue
		}
		out = append(out, normalizedBook{
			book: b, title: title, author: util.NormTitle(b.Author),
		})
	}
	return out
}

func (c normalizedCatalog) match(clipTitle, clipAuthor string) *model.Book {
	ct := util.NormTitle(clipTitle)
	ca := util.NormTitle(clipAuthor)
	var exact, prefixed []*normalizedBook
	for i := range c {
		b := &c[i]
		if ct == b.title {
			exact = append(exact, b)
		} else if strings.HasPrefix(ct, b.title) {
			prefixed = append(prefixed, b)
		}
	}
	for _, pool := range [][]*normalizedBook{exact, prefixed} {
		if len(pool) == 0 {
			continue
		}
		if ca != "" {
			for _, b := range pool {
				if b.author == ca {
					return b.book
				}
			}
		}
		longest := pool[0]
		longestRunes := utf8.RuneCountInString(longest.title)
		for _, b := range pool[1:] {
			if n := utf8.RuneCountInString(b.title); n > longestRunes {
				longest, longestRunes = b, n
			}
		}
		return longest.book
	}
	// Only the no-exact/no-prefix fallback needs the expensive similarity
	// ratio; compute it after the cheap pools have been exhausted.
	ctRunes := []rune(ct)
	var best *model.Book
	bestScore := -1.0
	for _, b := range c {
		score := clippings.SequenceRatio(ctRunes, []rune(b.title))
		if score > bestScore {
			bestScore = score
			best = b.book
		}
	}
	if best != nil && bestScore >= 0.92 {
		return best
	}
	return nil
}
