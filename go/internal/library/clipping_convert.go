package library

import (
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/go-kindle/clippings"
)

// fromClipping converts a parser result into the app domain model at the
// library boundary.
func fromClipping(c *clippings.Clipping) *model.Clipping {
	return &model.Clipping{
		ClipTitle:   c.ClipTitle,
		ClipAuthor:  c.ClipAuthor,
		Kind:        c.Kind,
		Location:    c.Location,
		LocationEnd: c.LocationEnd,
		Text:        c.Text,
		Added:       c.Added,
		Note:        c.Note,
	}
}
