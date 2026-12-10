package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeliveryJSONKeepsLegacyShapeReadable(t *testing.T) {
	var d Delivery
	old := `{"book_id":"b1","transport":"cloud","state":"sent","sku":"OLD","target":"KINDLE"}`
	if err := json.Unmarshal([]byte(old), &d); err != nil {
		t.Fatal(err)
	}
	if d.BookID != "b1" || d.ContentKey != "" {
		t.Fatalf("legacy JSON = %#v", d)
	}
	d.ContentKey = "v1:test"
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"content_key":"v1:test"`) {
		t.Fatalf("content_key missing from JSON: %s", data)
	}
	empty, err := json.Marshal(Delivery{BookID: "b1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), "content_key") {
		t.Fatalf("empty content_key should be omitted: %s", empty)
	}
}
