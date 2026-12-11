//go:build e2e

// Command inkbridge-e2e-live performs reversible live-account fixtures for the
// plan. It is never part of a release build.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/robinhoo1973/InkBridge/go/internal/omni"
)

func main() {
	var (
		op       = flag.String("op", "stats", "stats|add|edit|delete|list")
		book     = flag.String("book", "", "WeRead book id")
		content  = flag.String("content", "", "test note content")
		marker   = flag.String("marker", "INKBRIDGE_E2E", "test-note marker")
		reviewID = flag.String("review", "", "review id")
		bookmark = flag.String("bookmark", "", "bookmark id")
		rng      = flag.String("range", "", "highlight range")
		markText = flag.String("mark-text", "", "highlight text")
		uid      = flag.Int("uid", 0, "chapter uid")
	)
	flag.Parse()
	if *book == "" {
		fmt.Fprintln(os.Stderr, "-book is required")
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	var out any
	var err error
	switch *op {
	case "stats":
		var b, r int
		b, r, err = omni.LiveBookStats(*book)
		out = map[string]int{"bookmarks": b, "reviews": r}
	case "add":
		out, err = omni.LiveCreateTestNote(*book, *content)
	case "edit":
		err = omni.LiveEditTestNote(*reviewID, *content)
		out = map[string]any{"ok": err == nil}
	case "delete":
		err = omni.LiveDeleteTestNote(*book, omni.LiveNoteInfo{
			BookmarkID: *bookmark, ReviewID: *reviewID,
			Range: *rng, MarkText: *markText, ChapterUID: *uid,
		})
		out = map[string]any{"ok": err == nil}
	case "cycle":
		var pb, pr, ab, ar int
		pb, pr, ab, ar, err = omni.LiveNoteCycle(*book, *content)
		out = map[string]int{"pre_bookmarks": pb, "pre_reviews": pr, "post_bookmarks": ab, "post_reviews": ar}
	case "list":
		out, err = omni.LiveListNotes(*book, *marker)
	default:
		err = fmt.Errorf("unknown op %q", *op)
	}
	if err != nil {
		_ = enc.Encode(map[string]any{"error": err.Error()})
		os.Exit(1)
	}
	if err := enc.Encode(out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
