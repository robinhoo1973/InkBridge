package library

import (
	"testing"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestMatchGroupToBook(t *testing.T) {
	books := []*model.Book{
		{BookID: "1", Title: "三体", Author: "刘慈欣"},
		{BookID: "2", Title: "三体II", Author: "刘慈欣"},
	}
	if got := normalizeCatalog(books).match("三体", ""); got == nil || got.BookID != "1" {
		t.Fatalf("exact match = %#v", got)
	}
	if got := normalizeCatalog(books).match("三体II", ""); got == nil || got.BookID != "2" {
		t.Fatalf("exact long match = %#v", got)
	}
	if got := normalizeCatalog(books).match("三体", "刘慈欣"); got == nil || got.BookID != "1" {
		t.Fatalf("author match = %#v", got)
	}
}
