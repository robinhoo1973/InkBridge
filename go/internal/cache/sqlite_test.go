package cache

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

func TestAnnotationsRoundTripAndTombstones(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	anns := []model.Annotation{{Key: "a", Text: "一"}, {Key: "b", Text: "二"}}
	if err := s.SaveAnnotations("vid", "book", "mine", anns); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadAnnotations("vid", "book", "mine")
	if err != nil || !ok || len(got) != 2 || got[1].Key != "b" {
		t.Fatalf("load = %#v ok=%v err=%v", got, ok, err)
	}
	if err := s.SaveAnnotations("vid", "book", "mine", nil); err != nil {
		t.Fatal(err)
	}
	got, ok, err = s.LoadAnnotations("vid", "book", "mine")
	if err != nil || !ok || len(got) != 0 {
		t.Fatalf("empty load = %#v ok=%v err=%v", got, ok, err)
	}
	if err := s.AddTombstones("vid", "book", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := mustTombstones(t, s)["a"]; !ok {
		t.Fatal("tombstone missing")
	}
}

func TestMergeTombstonesKeepsCloudAction(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.AddTombstoneEntries("local", "book", []string{"k"}, []string{"text-id"}, "local"); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeTombstones("local", "vid"); err != nil {
		t.Fatal(err)
	}
	recs, err := s.TombstoneRecords("vid", "book")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Action != "local" || recs[0].TextKey != "text-id" {
		t.Fatalf("merged = %#v", recs)
	}
}

func TestDeliveryLedgerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		SKU: "ABC", Target: "KINDLE", CloudPath: "x.epub", ContentHash: "hash",
	}
	if err := s.SaveDelivery("vid", d); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadDelivery("vid", "b1", model.TransportCloud)
	if err != nil || !ok || got.SKU != "ABC" || got.State != model.DeliverySent {
		t.Fatalf("delivery = %#v ok=%v err=%v", got, ok, err)
	}
	if _, ok, _ := s.LoadDelivery("other", "b1", model.TransportCloud); ok {
		t.Fatal("delivery leaked across accounts")
	}
	rows, err := s.ListDeliveries("vid")
	if err != nil || len(rows) != 1 {
		t.Fatalf("list = %#v err=%v", rows, err)
	}
	if err := s.SaveDelivery("vid", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryMerged, SKU: "ABC",
	}); err != nil {
		t.Fatal(err)
	}
	got, _, _ = s.LoadDelivery("vid", "b1", model.TransportCloud)
	if got.State != model.DeliveryMerged {
		t.Fatalf("upsert state = %s", got.State)
	}
	if err := s.DeleteDelivery("vid", "b1", model.TransportCloud); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.LoadDelivery("vid", "b1", model.TransportCloud); ok {
		t.Fatal("delivery survived delete")
	}
}

func mustTombstones(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	got, err := s.Tombstones("vid", "book")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestOpenPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows ACLs do not use Unix mode bits")
	}
	dir := filepath.Join(t.TempDir(), "state")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("state dir mode = %o, want 700", perm)
	}
	dbPath := filepath.Join(dir, "state.db")
	info, err = os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("db mode = %o, want 600", perm)
	}
	for _, p := range []string{dbPath + "-wal", dbPath + "-shm"} {
		if info, err := os.Stat(p); err == nil {
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Fatalf("%s mode = %o, want 600", p, perm)
			}
		}
	}
}

func TestOpenPathWithDSNSpecialChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("'?' is not a valid Windows filename character")
	}
	dir := filepath.Join(t.TempDir(), "state?#%")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAnnotations("vid", "book", "mine", []model.Annotation{{Key: "k", Text: "t"}}); err != nil {
		s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, ok, err := s2.LoadAnnotations("vid", "book", "mine")
	if err != nil || !ok || len(got) != 1 || got[0].Key != "k" {
		t.Fatalf("load = %#v ok=%v err=%v", got, ok, err)
	}
}

func TestMergeDeliveriesKeepsNewerState(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().Unix()
	if err := s.SaveDelivery("local", model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDelivery("vid", model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryMerged, UpdatedAt: now + 10}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeDeliveries("local", "vid"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.LoadDelivery("vid", "b1", model.TransportCloud)
	if err != nil || !ok || got.State != model.DeliveryMerged {
		t.Fatalf("newer target state was overwritten: %#v ok=%v err=%v", got, ok, err)
	}
	if err := s.SaveDelivery("local", model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDeleted, UpdatedAt: now + 20}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeDeliveries("local", "vid"); err != nil {
		t.Fatal(err)
	}
	got, ok, err = s.LoadDelivery("vid", "b1", model.TransportCloud)
	if err != nil || !ok || got.State != model.DeliveryDeleted {
		t.Fatalf("newer source state was not applied: %#v ok=%v err=%v", got, ok, err)
	}
}

func TestMergeDeliveriesCopiesHistory(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().Unix()
	if err := s.SaveDeliveryHistory("local", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, ContentKey: "v2:local",
		SKU: "LOCAL", State: model.DeliverySent, UpdatedAt: now - 10,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDeliveryHistory("vid", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, ContentKey: "v2:vid",
		SKU: "VID", State: model.DeliverySent, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeDeliveries("local", "vid"); err != nil {
		t.Fatal(err)
	}
	history, err := s.ListDeliveryHistory("vid", "b1", model.TransportCloud)
	if err != nil || len(history) != 2 {
		t.Fatalf("merged history = %#v err=%v", history, err)
	}
	keys := map[string]bool{}
	for _, h := range history {
		keys[h.ContentKey] = true
	}
	if !keys["v2:local"] || !keys["v2:vid"] {
		t.Fatalf("history keys = %#v", history)
	}
}

func TestAccountScopeAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveBookInfo("v1", "b", []byte(`{"x":1}`), 1); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.LoadBookInfo("v2", "b"); ok {
		t.Fatal("book info leaked across accounts")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if data, ok, err := s2.LoadBookInfo("v1", "b"); err != nil || !ok || string(data) != `{"x":1}` {
		t.Fatalf("persisted = %q ok=%v err=%v", data, ok, err)
	}
}

func TestMigrationUpgradesOldDeliverySchema(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
CREATE TABLE deliveries(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  transport TEXT NOT NULL,
  state TEXT NOT NULL,
  sku TEXT NOT NULL DEFAULT '',
  asin TEXT NOT NULL DEFAULT '',
  target TEXT NOT NULL DEFAULT '',
  usb_path TEXT NOT NULL DEFAULT '',
  cloud_path TEXT NOT NULL DEFAULT '',
  content_hash TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, transport)
);
CREATE TABLE annotation_sets(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, kind)
);
CREATE TABLE note_tombstones(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  key TEXT NOT NULL,
  deleted_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, key)
);
INSERT INTO deliveries(account,book_id,transport,state,sku,target,content_hash,created_at,updated_at)
VALUES('old','b1','cloud','sent','OLDSKU','KINDLE','oldhash',1,2);
INSERT INTO annotation_sets(account,book_id,kind,updated_at) VALUES('old','b1','mine',3);
INSERT INTO note_tombstones(account,book_id,key,deleted_at) VALUES('old','b1','k1',4);
`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Opening must upgrade the old fixture in place.
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	d, ok, err := s.LoadDelivery("old", "b1", model.TransportCloud)
	if err != nil || !ok {
		_ = s.Close()
		t.Fatalf("old row lost: %#v ok=%v err=%v", d, ok, err)
	}
	if d.ContentKey != "" {
		_ = s.Close()
		t.Fatalf("old row unexpectedly has content key %q", d.ContentKey)
	}
	d.ContentKey = "v1:test"
	if err := s.SaveDelivery("old", d); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.SaveDeliveryHistory("old", d); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// A second open must be idempotent and preserve the upgraded data.
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok, err := s.LoadDelivery("old", "b1", model.TransportCloud)
	if err != nil || !ok || stored.ContentKey != "v1:test" {
		_ = s.Close()
		t.Fatalf("content key not persisted: %#v ok=%v err=%v", stored, ok, err)
	}
	history, err := s.ListDeliveryHistory("old", "b1", model.TransportCloud)
	if err != nil || len(history) != 1 || history[0].ContentKey != "v1:test" || history[0].SKU != "OLDSKU" {
		_ = s.Close()
		t.Fatalf("history = %#v err=%v", history, err)
	}
	defer s.Close()
	for _, col := range []string{"content_key"} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('deliveries') WHERE name=?`, col).Scan(&n); err != nil || n != 1 {
			t.Fatalf("deliveries.%s missing: n=%d err=%v", col, n, err)
		}
	}
	for _, col := range []string{"json_mtime", "json_size"} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('annotation_sets') WHERE name=?`, col).Scan(&n); err != nil || n != 1 {
			t.Fatalf("annotation_sets.%s missing: n=%d err=%v", col, n, err)
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('note_tombstones') WHERE name='text_key'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("note_tombstones.text_key missing: n=%d err=%v", n, err)
	}
}

func TestFailedMigrationRollsBackEverySchemaChange(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	// The table/index namespace collision makes the post-ALTER content_key
	// index fail. The whole migration must roll back, including the ALTER.
	_, err = db.Exec(`
CREATE TABLE deliveries(
  account TEXT NOT NULL, book_id TEXT NOT NULL, transport TEXT NOT NULL,
  state TEXT NOT NULL, sku TEXT NOT NULL DEFAULT '', asin TEXT NOT NULL DEFAULT '',
  target TEXT NOT NULL DEFAULT '', usb_path TEXT NOT NULL DEFAULT '',
  cloud_path TEXT NOT NULL DEFAULT '', content_hash TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, transport)
);
CREATE TABLE idx_deliveries_content_key(x TEXT);
`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()
	if s, err := Open(dir); err == nil {
		_ = s.Close()
		t.Fatal("migration unexpectedly succeeded")
	}
	check, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var n int
	if err := check.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('deliveries') WHERE name='content_key'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("failed migration left content_key behind")
	}
	var history int
	if err := check.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='delivery_history'`).Scan(&history); err != nil {
		t.Fatal(err)
	}
	if history != 0 {
		t.Fatal("failed migration left delivery_history behind")
	}
}

func TestLoadDeliveryAnyAccountPrefersActiveState(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().Unix()
	if err := s.SaveDelivery("a", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		Target: "K1", SKU: "ACTIVE", ContentKey: "v2:active", UpdatedAt: now - 100,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDelivery("b", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDeleted,
		Target: "K1", SKU: "DELETED", ContentKey: "v2:deleted", UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	d, ok, err := s.LoadDeliveryAnyAccount("b1", model.TransportCloud, "K1")
	if err != nil || !ok || d.Account != "a" || d.State != model.DeliverySent {
		t.Fatalf("active row was hidden by newer tombstone: %#v ok=%v err=%v", d, ok, err)
	}
	if err := s.SaveDelivery("c", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		Target: "K1", SKU: "NEWER", ContentKey: "v2:newer", UpdatedAt: now - 10,
	}); err != nil {
		t.Fatal(err)
	}
	d, ok, err = s.LoadDeliveryAnyAccount("b1", model.TransportCloud, "K1")
	if err != nil || !ok || d.Account != "c" {
		t.Fatalf("newest active row not chosen: %#v ok=%v err=%v", d, ok, err)
	}
}

func TestMarkDeliveryDeletedAnyAccount(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, account := range []string{"a", "b"} {
		if err := s.SaveDelivery(account, model.Delivery{
			BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
			SKU: "SKU-" + account, CloudPath: account + ".azw3", ContentKey: "v2:" + account,
		}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.MarkDeliveryDeletedAnyAccount("b1", model.TransportCloud)
	if err != nil || n != 2 {
		t.Fatalf("marked rows = %d err=%v", n, err)
	}
	for _, account := range []string{"a", "b"} {
		d, ok, err := s.LoadDelivery(account, "b1", model.TransportCloud)
		if err != nil || !ok || d.State != model.DeliveryDeleted || d.CloudPath != "" || d.SKU == "" {
			t.Fatalf("row %s = %#v ok=%v err=%v", account, d, ok, err)
		}
	}
}

func TestLoadDeliveryAnyAccountIgnoresScopeAndFiltersTarget(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveDelivery("a", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		Target: "K1", SKU: "SKU1", ContentKey: "v1:a",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveDelivery("b", model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		Target: "K2", SKU: "SKU2", ContentKey: "v1:b",
	}); err != nil {
		t.Fatal(err)
	}
	d, ok, err := s.LoadDeliveryAnyAccount("b1", model.TransportCloud, "")
	if err != nil || !ok || d.Account == "" {
		t.Fatalf("any-account load = %#v ok=%v err=%v", d, ok, err)
	}
	d, ok, err = s.LoadDeliveryAnyAccount("b1", model.TransportCloud, "K1")
	if err != nil || !ok || d.Account != "a" || d.SKU != "SKU1" {
		t.Fatalf("target-filtered load = %#v ok=%v err=%v", d, ok, err)
	}
	if _, ok, err := s.LoadDeliveryAnyAccount("missing", model.TransportCloud, ""); err != nil || ok {
		t.Fatalf("missing load ok=%v err=%v", ok, err)
	}
}
