package model

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

// Clipping is one parsed Kindle My Clippings entry in the app domain. The
// go-kindle/clippings parser is converted at the library boundary.
type Clipping struct {
	ClipTitle   string
	ClipAuthor  string
	Kind        string // highlight | note | bookmark | consumed-note
	Location    *int
	LocationEnd *int
	Text        string
	Added       string
	Note        string
}

// StableKey is the persisted ledger identity for the clipping. Its payload
// format is frozen; TestClippingStableKey pins it with golden hashes.
func (c *Clipping) StableKey() string {
	payload := "[" + strings.Join([]string{
		jsonQuote(c.ClipTitle),
		jsonQuote(c.Kind),
		jsonQuote(c.Text),
		jsonQuote(c.Note),
		jsonNullableInt(c.Location),
		jsonNullableInt(c.LocationEnd),
		jsonQuote(c.Added),
	}, ", ") + "]"
	sum := sha1.Sum([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func jsonQuote(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func jsonNullableInt(v *int) string {
	if v == nil {
		return "null"
	}
	return strconv.Itoa(*v)
}
