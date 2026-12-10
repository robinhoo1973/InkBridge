package epubbuild

import (
	"strings"
	"testing"
)

func TestMergeChapterBodiesCombinesConcatenatedDocuments(t *testing.T) {
	in := `<?xml version="1.0"?><html><head><title>A</title></head><body><p>one</p></body></html>` +
		`<?xml version="1.0"?><html><head><title>B</title></head><body><p>two</p></body></html>`
	got := mergeChapterBodies(in, "章")
	if strings.Count(got, "<body") != 1 || !strings.Contains(got, "<p>one</p>") || !strings.Contains(got, "<p>two</p>") {
		t.Fatalf("merged = %q", got)
	}
	if !strings.Contains(got, "<title>A</title>") {
		t.Fatalf("head lost: %q", got)
	}
}

func TestMergeChapterBodiesMalformedHead(t *testing.T) {
	in := `<html><head><title>A</title><body><p>one</p></body></html>` +
		`<html><head></head><body><p>two</p></body></html>`
	got := mergeChapterBodies(in, "章")
	if strings.Count(got, "<body") != 1 {
		t.Fatalf("body count = %d: %q", strings.Count(got, "<body"), got)
	}
	if strings.Count(got, "<p>one</p>") != 1 || strings.Count(got, "<p>two</p>") != 1 {
		t.Fatalf("content duplicated or lost: %q", got)
	}
}

func TestMergeChapterBodiesLeavesSingleDocument(t *testing.T) {
	in := `<html><body><p>x</p></body></html>`
	if got := mergeChapterBodies(in, "章"); got != in {
		t.Fatalf("single doc changed: %q", got)
	}
}

func TestPostProcessImagesFixesCoverAndDropsBroken(t *testing.T) {
	b := &chapterBuilder{images: map[string]string{"cover.jpg": "images/cover.jpg"}, used: map[string]bool{}}
	in := `<p><img src="../Images/device_phone_frontcover.jpg" alt="封面" /></p>` +
		`<p><img src="https://bad.example/x.png" /></p>` +
		`<p><img src="../images/missing.png" alt="图注" /></p>` +
		`<p><img src="../images/ok.png" /></p>`
	b.images["ok.png"] = "images/ok.png"
	got := postProcessImages(in, b, "images/cover.jpg")
	if !strings.Contains(got, "../images/cover.jpg") || strings.Contains(got, "device_phone") {
		t.Fatalf("cover not rewritten: %q", got)
	}
	if strings.Contains(got, "bad.example") {
		t.Fatalf("remote broken image kept: %q", got)
	}
	if !strings.Contains(got, "图注") || strings.Contains(got, "missing.png") {
		t.Fatalf("broken alt handling: %q", got)
	}
	if !strings.Contains(got, "../images/ok.png") {
		t.Fatalf("valid image dropped: %q", got)
	}
}
