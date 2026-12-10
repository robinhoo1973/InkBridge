package service

import (
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// toEpubNotes keeps the EPUB builder independent of the WeRead model.
func toEpubNotes(anns []model.Annotation) []epub.Note {
	out := make([]epub.Note, len(anns))
	for i, a := range anns {
		out[i] = epub.Note{
			Key:          a.Key,
			Kind:         a.Kind,
			ChapterTitle: a.ChapterTitle,
			Range:        a.Range,
			Text:         a.Text,
			Note:         a.Note,
			IsMine:       a.IsMine,
			Visibility:   a.Visibility,
			Author:       a.Author,
			SourceKind:   a.SourceKind,
			Likes:        a.Likes,
			Users:        a.Users,
			Star:         a.Star,
		}
	}
	return out
}
