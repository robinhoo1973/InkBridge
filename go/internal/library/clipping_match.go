package library

import (
	"strings"
	"unicode/utf8"

	"github.com/robinhoo1973/InkBridge/go/internal/clippings"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
)

// MatchGroupToBook matches a My Clippings group to a catalog book. It stays
// in the app layer because it needs catalog policy and model.Book.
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
		score := clippings.SequenceRatio(ctRunes, []rune(bt))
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
