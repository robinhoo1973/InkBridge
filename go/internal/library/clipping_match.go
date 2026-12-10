package library

import (
	"strings"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
	"github.com/robinhoo1973/go-kindle/clippings"
)

type normalizedBook struct {
	book   *model.Book
	title  string
	runes  []rune
	author string
}

// MatchGroupToBook matches a My Clippings group to a catalog book. It stays
// in the app layer because it needs catalog policy and model.Book.
func MatchGroupToBook(books []*model.Book, clipTitle, clipAuthor string) *model.Book {
	ct := util.NormTitle(clipTitle)
	ca := util.NormTitle(clipAuthor)
	normalized := make([]normalizedBook, 0, len(books))
	var exact, prefixed []*normalizedBook
	for _, b := range books {
		title := util.NormTitle(b.Title)
		if title == "" {
			continue
		}
		nb := normalizedBook{
			book: b, title: title, runes: []rune(title),
			author: util.NormTitle(b.Author),
		}
		normalized = append(normalized, nb)
		item := &normalized[len(normalized)-1]
		if ct == title {
			exact = append(exact, item)
		} else if strings.HasPrefix(ct, title) {
			prefixed = append(prefixed, item)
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
		for _, b := range pool[1:] {
			if len(b.runes) > len(longest.runes) {
				longest = b
			}
		}
		return longest.book
	}
	// Only the no-exact/no-prefix fallback needs the expensive similarity
	// ratio; compute it after the cheap pools have been exhausted.
	ctRunes := []rune(ct)
	var best *model.Book
	bestScore := -1.0
	for _, b := range normalized {
		score := clippings.SequenceRatio(ctRunes, b.runes)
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
