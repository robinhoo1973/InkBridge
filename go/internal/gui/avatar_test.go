package gui

import (
	"image"
	"testing"
)

func TestAvatarReplacesPlaceholderResource(t *testing.T) {
	b := newAvatarButton(nil)
	if b.img.Resource == nil {
		t.Fatal("placeholder avatar resource missing")
	}
	b.SetImage(image.NewRGBA(image.Rect(0, 0, 32, 32)))
	if b.img.Resource != nil || b.img.Image == nil {
		t.Fatal("avatar image must replace the placeholder resource")
	}
	b.Reset()
	if b.img.Resource == nil || b.img.Image != nil {
		t.Fatal("avatar reset must restore the placeholder resource")
	}
}
