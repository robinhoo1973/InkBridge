package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/cloud"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

type fakeCloudSender struct {
	authorized bool
	sent       int
	lastTarget string
	lastPath   string
	sku        string
	err        error
	onSend     func()
}

func (f *fakeCloudSender) Authorized() bool { return f.authorized }

func (f *fakeCloudSender) Devices(context.Context) ([]cloud.Device, error) {
	return []cloud.Device{{Name: "Kindle", Serial: "SERIAL"}}, nil
}

func (f *fakeCloudSender) SendFile(_ context.Context, path, _, _, target string) (string, error) {
	f.sent++
	f.lastPath = path
	f.lastTarget = target
	if f.onSend != nil {
		f.onSend()
	}
	if f.err != nil {
		return "", f.err
	}
	if f.sku == "" {
		f.sku = "CLOUDSKU0123456789ABCDEF"
	}
	return f.sku, nil
}

func testDelivery(t *testing.T, app *App, bookID string, transport model.Transport) (model.Delivery, bool) {
	t.Helper()
	d, ok, err := app.delivery(bookID, transport)
	if err != nil {
		t.Fatal(err)
	}
	return d, ok
}

func markTestEPUBCurrent(t *testing.T, app *App, dir string) {
	t.Helper()
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	mine, public := app.noteCounts("b1")
	meta["generator_version"] = 6
	meta["my_notes"] = mine
	meta["public_notes"] = public
	meta["note_hash"] = app.noteHash("b1")
	meta["format"] = "epub"
	if err := state.Save(filepath.Join(dir, "metadata.json"), meta); err != nil {
		t.Fatal(err)
	}
}

func TestSendCloudEligibilityAndLedger(t *testing.T) {
	app, root, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "CLOUDSKU0123456789ABCDEF"}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}

	got, err := app.SendCloud(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fake.sent != 1 || fake.lastTarget != "KINDLE" || got.CloudSKU != fake.sku || got.Transport != model.TransportCloud {
		t.Fatalf("send = %#v, calls=%d target=%q", got, fake.sent, fake.lastTarget)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliverySent || d.SKU != fake.sku {
		t.Fatalf("ledger = %#v ok=%v", d, ok)
	}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatalf("idempotent resend: %v", err)
	}
	if fake.sent != 1 {
		t.Fatalf("duplicate cloud send: %d calls", fake.sent)
	}
	// A crash after the pending write has no SKU; after a grace period the
	// same book may be retried instead of being stuck forever.
	d.State = model.DeliveryPending
	d.SKU = ""
	d.UpdatedAt = time.Now().Add(-2 * time.Minute).Unix()
	if err := app.saveDelivery(d); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatalf("stale pending retry: %v", err)
	}
	if fake.sent != 2 {
		t.Fatalf("stale pending did not retry: %d calls", fake.sent)
	}

	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	usbBook := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf, EPUBPath: epub}
	if err := app.CloudEligible(usbBook); err == nil || !strings.Contains(err.Error(), "USB") {
		t.Fatalf("USB copy must block cloud send, got %v", err)
	}
	app.AttachKindle(root, false)
	if err := app.CloudEligible(&model.Book{BookID: "b2", Title: "另一本"}); err == nil {
		t.Fatal("mounted Kindle must block cloud send")
	}
}

func TestReconcileKindleKeepsUSBAndMergesSidecar(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	usb := filepath.Join(docs, "测试.azw3")
	alias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(usb, []byte("usb-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("cloud-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sdrPath(usb), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sdrPath(alias), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdrPath(usb), "usb.azw3f"), []byte("usb-pos"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdrPath(alias), "cloud.azw3f"), []byte("cloud-pos"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: usb, AliasPaths: []string{alias}, LocalAZW3: true}
	dups := app.KindleDuplicates([]*model.Book{b})
	if len(dups) != 1 || dups[0].CloudPath != alias {
		t.Fatalf("duplicates = %#v", dups)
	}
	if err := app.ReconcileKindle(context.Background(), dups, map[string]model.Transport{b.BookID: model.TransportUSB}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatalf("cloud copy survived: %v", err)
	}
	if data, _ := os.ReadFile(usb); string(data) != "usb-copy" {
		t.Fatalf("USB copy changed: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(sdrPath(usb), "cloud.azw3f")); string(data) != "cloud-pos" {
		t.Fatalf("cloud sidecar not merged: %q", data)
	}
	if _, err := os.Stat(sdrPath(alias)); !os.IsNotExist(err) {
		t.Fatalf("cloud sidecar survived: %v", err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportUSB)
	if !ok || d.State != model.DeliveryMerged || d.USBPath != usb {
		t.Fatalf("usb ledger = %#v ok=%v", d, ok)
	}
}

func TestReconcileKindleCanKeepCloudBytesUnderUSBName(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	usb := filepath.Join(docs, "测试.azw3")
	alias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(usb, []byte("usb-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("cloud-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: usb, AliasPaths: []string{alias}, LocalAZW3: true}
	dups := app.KindleDuplicates([]*model.Book{b})
	if err := app.ReconcileKindle(context.Background(), dups, map[string]model.Transport{b.BookID: model.TransportCloud}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(usb); string(data) != "cloud-copy" {
		t.Fatalf("kept USB bytes: %q", data)
	}
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatal("cloud alias survived")
	}
}

func TestAttachDeliveriesFindsCloudFileBySKU(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "53F1C785BE8941DE89F1EE0DB3AD762E"
	cloudPath := filepath.Join(root, "documents", "Amazon Title_"+sku+".azw3")
	if err := os.WriteFile(cloudPath, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku,
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "微信读书标题"}
	app.attachDeliveries([]*model.Book{b})
	if b.CloudPath != cloudPath || b.Transport != model.TransportCloud {
		t.Fatalf("attached = %#v", b)
	}
}

func TestNormalizeCloudOnlyRenamesToUSBStyle(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	alias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(alias, []byte("cloud-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sdrPath(alias), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdrPath(alias), "x.azw3f"), []byte("pos"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", AliasPaths: []string{alias}}
	app.NormalizeCloudCopies(context.Background(), []*model.Book{b})
	want := filepath.Join(docs, "测试.azw3")
	if b.Shelf != want || b.LocalAZW3 == false {
		t.Fatalf("normalized = %#v", b)
	}
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatal("cloud alias survived rename")
	}
	if data, _ := os.ReadFile(want); string(data) != "cloud-copy" {
		t.Fatalf("renamed bytes = %q", data)
	}
	if _, err := os.Stat(filepath.Join(sdrPath(want), "x.azw3f")); err != nil {
		t.Fatalf("sidecar missing: %v", err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDownloaded || d.SKU != "ABCDEFGHIJKLMNOPQRSTUVWXYZ123456" {
		t.Fatalf("cloud ledger = %#v ok=%v", d, ok)
	}
}

func TestAbandonCloudDownloadRemovesPartialAndMarksDeleted(t *testing.T) {
	app, root, _ := newTestApp(t)
	partial := filepath.Join(root, "documents", "测试_CLOUD1234567890ABCDEF.tmp_content.partial")
	if err := os.WriteFile(partial, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	sku := "CLOUD1234567890ABCDEF"
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku,
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudSKU: sku, CloudState: model.DeliverySent}
	if err := app.AbandonCloudDownload(b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatal("partial download survived overwrite")
	}
	if b.CloudState != model.DeliveryDeleted || b.Transport != "" {
		t.Fatalf("book state = %#v", b)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("cloud ledger = %#v ok=%v", d, ok)
	}
	if err := app.USBEligibleForWrite(b); err != nil {
		// Root is mounted in newTestApp.
		t.Fatalf("USB still blocked after abandoning cloud: %v", err)
	}
}

func TestDeleteKindleClosesCloudRowRegardlessOfTransport(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf, Transport: model.TransportUSB, Staged: filepath.Join(app.Paths.StageDir, "b1.azw3")}
	if err := app.DeleteKindle(b); err != nil {
		t.Fatal(err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("cloud row was not closed: %#v ok=%v", d, ok)
	}
}

func TestCacheDBAfterCloseStaysClosed(t *testing.T) {
	app, _, _ := newTestApp(t)
	if app.cacheDB() == nil {
		t.Fatal("cache did not open")
	}
	app.Close()
	if app.cacheDB() != nil {
		t.Fatal("cache reopened after Close")
	}
}

func TestDeleteLocalNoteRefusesWithoutCacheStore(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.cacheClosed = true
	if err := app.DeleteLocalNote("b1", "k1", true); err == nil {
		t.Fatal("deletion must be refused when tombstones cannot be persisted")
	}
}

func TestDeleteKindleRemovesCloudSKUAlias(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "ABCDEFGHIJKLMNOPQRSTUVWXYZ123456"
	alias := filepath.Join(root, "documents", "测试_"+sku+".azw3")
	if err := os.WriteFile(alias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	sdr := filepath.Join(root, "documents", "测试_"+sku+".sdr")
	if err := os.MkdirAll(sdr, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudSKU: sku, AliasPaths: []string{alias}}
	if err := app.DeleteKindle(b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatal("cloud SKU alias survived DeleteKindle")
	}
	if _, err := os.Stat(sdr); !os.IsNotExist(err) {
		t.Fatal("cloud SKU sidecar survived DeleteKindle")
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("cloud row = %#v ok=%v", d, ok)
	}
}

func TestAttachDeliveriesBackfillDoesNotHashUSB(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.attachDeliveries([]*model.Book{{BookID: "b1", Title: "测试", Shelf: shelf}})
	d, ok := testDelivery(t, app, "b1", model.TransportUSB)
	if !ok || d.State != model.DeliverySent {
		t.Fatalf("usb row = %#v ok=%v", d, ok)
	}
	if d.ContentHash != "" {
		t.Fatalf("read path still hashes USB file: %q", d.ContentHash)
	}
}

func TestDeliveryReadErrorFailsClosed(t *testing.T) {
	app, _, _ := newTestApp(t)
	store := app.cacheDB()
	if store == nil {
		t.Fatal("cache unavailable")
	}
	_ = store.Close()
	if _, _, err := app.delivery("b1", model.TransportCloud); err == nil {
		t.Fatal("closed ledger must return an error")
	}
	app.SetRoot("")
	if err := app.CloudEligible(&model.Book{BookID: "b1", Title: "测试"}); err == nil {
		t.Fatal("CloudEligible must fail closed when the ledger cannot be read")
	}
}

func TestSendCloudNoTargetDoesNotBuild(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.SetRoot("")
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "")
	b := &model.Book{BookID: "b1", Title: "测试"}
	if _, err := app.SendCloud(context.Background(), b, nil); err == nil || !strings.Contains(err.Error(), "未设置 Kindle 设备") {
		t.Fatalf("expected target validation before build, got %v", err)
	}
}

func TestSendCloudTargetChangeIsNotIdempotent(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "CLOUDSKU0123456789ABCDEF"}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 1 || fake.lastTarget != "KINDLE" {
		t.Fatalf("first send = %d target=%q", fake.sent, fake.lastTarget)
	}
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "OTHER")
	if _, err := app.SendCloud(context.Background(), b, nil); err == nil {
		t.Fatal("target change must not inherit the old target's sent state")
	}
	if fake.sent != 1 {
		t.Fatalf("unexpected duplicate send after target change: %d", fake.sent)
	}
}

func TestSendCloudLedgerFailureAfterUploadStillSucceeds(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "CLOUDSKU0123456789ABCDEF"}
	fake.onSend = func() {
		if app.cacheStore != nil {
			_ = app.cacheStore.Close()
		}
	}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	got, err := app.SendCloud(context.Background(), b, nil)
	if err != nil {
		t.Fatalf("upload success must not become a send failure: %v", err)
	}
	if fake.sent != 1 || got.CloudState != model.DeliverySent || got.CloudSKU != fake.sku {
		t.Fatalf("got=%#v sent=%d", got, fake.sent)
	}
	markers := state.Load(filepath.Join(app.Paths.StateDir, "cloud-reconcile.json"), map[string]any{})
	if _, ok := markers["b1"].(map[string]any); !ok {
		t.Fatalf("reconcile marker missing: %#v", markers)
	}
}

func TestSendCloudRepairsLedgerFromReconcileMarker(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	hash, err := fileHash(context.Background(), epub)
	if err != nil {
		t.Fatal(err)
	}
	sku := "CLOUDSKU0123456789ABCDEF"
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryPending,
		Target: "KINDLE", ContentHash: hash,
	}); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(app.Paths.StateDir, "cloud-reconcile.json")
	if err := state.Save(markerPath, map[string]any{
		"b1": map[string]any{"hash": hash, "sku": sku, "target": "KINDLE"},
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeCloudSender{authorized: true, sku: sku}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	got, err := app.SendCloud(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("marker-matched retry re-uploaded: %d", fake.sent)
	}
	if got.CloudState != model.DeliverySent || got.CloudSKU != sku {
		t.Fatalf("got=%#v", got)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliverySent || d.SKU != sku {
		t.Fatalf("ledger not repaired: %#v ok=%v", d, ok)
	}
	markers := state.Load(markerPath, map[string]any{})
	if _, ok := markers["b1"]; ok {
		t.Fatalf("marker not cleared: %#v", markers)
	}
}

func TestCatalogMarksEditedNoteTextStale(t *testing.T) {
	app, _, _ := newTestApp(t)
	if err := app.saveNotesCache("b1", noteKindMine, []model.Annotation{{Key: "k1", Text: "old text", Note: "n"}}); err != nil {
		t.Fatal(err)
	}
	oldHash := app.noteHash("b1")
	cacheDir := filepath.Join(app.RootPath(), "koreader", "weread", "cache", "b1")
	metaPath := filepath.Join(cacheDir, "metadata.json")
	meta := state.Load(metaPath, map[string]any{})
	meta["generator_version"] = 6
	meta["my_notes"] = 1
	meta["public_notes"] = 0
	meta["note_hash"] = oldHash
	if err := state.Save(metaPath, meta); err != nil {
		t.Fatal(err)
	}
	// Same count, different content: only the hash can detect this edit.
	if err := app.saveNotesCache("b1", noteKindMine, []model.Annotation{{Key: "k1", Text: "edited text", Note: "n"}}); err != nil {
		t.Fatal(err)
	}
	books, err := app.Catalog(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range books {
		if b.BookID != "b1" {
			continue
		}
		if !b.Stale || !b.NotesOutOfSync {
			t.Fatalf("edited note not marked stale: %#v", b)
		}
		return
	}
	t.Fatal("book b1 missing from catalog")
}

func TestPreferSQLiteStateIgnoresCorruptJSON(t *testing.T) {
	app, _, _ := newTestApp(t)
	store := app.cacheDB()
	if store == nil {
		t.Fatal("cache unavailable")
	}
	if err := store.SaveAppState("state", []byte(`{"books":{"src":"db"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(app.Paths.StateFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app.Paths.StateFile, []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(app.Paths.StateFile, future, future); err != nil {
		t.Fatal(err)
	}
	app.State = map[string]any{"books": map[string]any{"src": "default"}}
	app.preferSQLiteState()
	books, _ := app.State["books"].(map[string]any)
	if books["src"] != "db" {
		t.Fatalf("corrupt JSON overrode DB: %#v", app.State)
	}
	data, ok, err := store.LoadAppState("state")
	if err != nil || !ok || !strings.Contains(string(data), "db") {
		t.Fatalf("DB copy was overwritten: %q ok=%v err=%v", data, ok, err)
	}
}

func TestCloudPresentKeysNormalizesLegacyPrefix(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.Ledger = map[string]any{"annotations": map[string]any{
		"b1:k1": map[string]any{"book_id": "b1", "cloud_present": true},
		"k2":    map[string]any{"book_id": "b1", "cloud_present": true},
		"b2:k3": map[string]any{"book_id": "b2", "cloud_present": true},
	}}
	got := app.cloudPresentKeys("b1")
	for _, key := range []string{"b1:k1", "k1", "k2", "b1:k2"} {
		if !got[key] {
			t.Fatalf("cloudPresentKeys missing %q: %#v", key, got)
		}
	}
	if got["b2:k3"] || got["k3"] {
		t.Fatalf("another book's key leaked: %#v", got)
	}
}

func TestMarkUSBDeliveredDoesNotMergePendingCloud(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryPending, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf}
	if err := app.MarkUSBDelivered(b); err != nil {
		t.Fatal(err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryPending {
		t.Fatalf("pending cloud row was merged: %#v ok=%v", d, ok)
	}
}

func TestMarkUSBDeliveredMergesConsumedDownloaded(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDownloaded, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf}
	if err := app.MarkUSBDelivered(b); err != nil {
		t.Fatal(err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryMerged {
		t.Fatalf("consumed downloaded row not merged: %#v ok=%v", d, ok)
	}
}

func TestMarkUSBDeliveredKeepsDownloadedWithLeftoverAlias(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	alias := filepath.Join(root, "documents", "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDownloaded, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: shelf, AliasPaths: []string{alias}}
	if err := app.MarkUSBDelivered(b); err != nil {
		t.Fatal(err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDownloaded {
		t.Fatalf("leftover cloud alias must not be merged: %#v ok=%v", d, ok)
	}
}

func TestAttachDeliveriesPreservesDeletedUSBTombstone(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportUSB, State: model.DeliveryDeleted, USBPath: shelf}); err != nil {
		t.Fatal(err)
	}
	app.attachDeliveries([]*model.Book{{BookID: "b1", Title: "测试", Shelf: shelf}})
	d, ok := testDelivery(t, app, "b1", model.TransportUSB)
	if !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("deleted USB tombstone was resurrected: %#v ok=%v", d, ok)
	}
}

func TestAttachDeliveriesDoesNotMergePendingCloud(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportUSB, State: model.DeliverySent, USBPath: shelf}); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryPending, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	app.attachDeliveries([]*model.Book{{BookID: "b1", Title: "测试", Shelf: shelf}})
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryPending {
		t.Fatalf("pending cloud row was auto-merged: %#v ok=%v", d, ok)
	}
}

func TestCloudEligibleFailsClosedForUnmountedUSBRow(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	missing := filepath.Join(root, "documents", "missing.azw3")
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportUSB, State: model.DeliverySent, USBPath: missing}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: missing}
	if err := app.CloudEligible(b); err == nil {
		t.Fatal("unmounted USB ledger row must fail closed, not be treated as stale")
	}
}

func TestCloudEligibleBlocksExistingCloudAliasWithoutLedger(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	alias := filepath.Join(root, "documents", "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(alias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudPath: alias}
	if err := app.CloudEligible(b); err == nil {
		t.Fatal("existing cloud alias must block a repeat send")
	}
}

func TestCloudEligibleFailsClosedForUnmountedDownloadedRow(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.SetRoot("")
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDownloaded, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	if err := app.CloudEligible(&model.Book{BookID: "b1", Title: "测试"}); err == nil {
		t.Fatal("unmounted downloaded row must fail closed, not allow a resend")
	}
}

func TestCloudEligibleBlocksDownloadedWithAlias(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	alias := filepath.Join(root, "documents", "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(alias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDownloaded, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudPath: alias}
	if err := app.CloudEligible(b); err == nil {
		t.Fatal("downloaded cloud alias must block a repeat send")
	}
}

func TestCloudEligibleIgnoresPurchasedASIN(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	purchased := filepath.Join(root, "documents", "测试_B012345678.azw3")
	if err := os.WriteFile(purchased, []byte("purchased"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", AliasPaths: []string{purchased}}
	if err := app.CloudEligible(b); err != nil {
		t.Fatalf("purchased ASIN must not block cloud send: %v", err)
	}
}

func TestUSBEligibleResetsStaleDownloadedRow(t *testing.T) {
	app, _, _ := newTestApp(t)
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDownloaded, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试"}
	if err := app.USBEligibleForWrite(b); err != nil {
		t.Fatalf("stale downloaded row must be recoverable: %v", err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDeleted || d.Error == "" {
		t.Fatalf("ledger = %#v ok=%v", d, ok)
	}
	if b.CloudState != model.DeliveryDeleted {
		t.Fatalf("book state = %#v", b)
	}
}

func TestUSBEligibleBlocksPendingCloud(t *testing.T) {
	app, _, _ := newTestApp(t)
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryPending, SKU: "SKU"}); err != nil {
		t.Fatal(err)
	}
	if err := app.USBEligibleForWrite(&model.Book{BookID: "b1", Title: "测试"}); err == nil {
		t.Fatal("pending cloud delivery must block USB write")
	}
}

func TestUSBEligibleBlocksCloudAliasOnDisk(t *testing.T) {
	app, root, _ := newTestApp(t)
	alias := filepath.Join(root, "documents", "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(alias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", AliasPaths: []string{alias}}
	if err := app.USBEligibleForWrite(b); err == nil {
		t.Fatal("cloud alias on disk must block USB write before merge")
	}
}

func TestAbandonCloudDownloadWithoutDeviceResetsLedger(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "CLOUD1234567890ABCDEF"
	alias := filepath.Join(root, "documents", "测试_"+sku+".azw3")
	if err := os.WriteFile(alias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.SetRoot("")
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudSKU: sku, CloudState: model.DeliverySent, AliasPaths: []string{alias}}
	if err := app.AbandonCloudDownload(b); err != nil {
		t.Fatal(err)
	}
	if b.CloudState != model.DeliveryDeleted || b.Transport != "" {
		t.Fatalf("book state = %#v", b)
	}
	if _, err := os.Stat(alias); err != nil {
		t.Fatalf("device file changed during ledger-only reset: %v", err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliveryDeleted || d.Error == "" {
		t.Fatalf("ledger = %#v ok=%v", d, ok)
	}
}

func TestAbandonCloudDownloadRemovesKFXBySKU(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "CLOUD1234567890ABCDEF"
	path := filepath.Join(root, "documents", "测试_"+sku+".kfx")
	if err := os.WriteFile(path, []byte("kfx"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudSKU: sku, CloudState: model.DeliverySent}
	if err := app.AbandonCloudDownload(b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("KFX cloud copy survived abandon")
	}
}

func TestAbandonCloudDownloadIgnoresTitleOnlyPartial(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "CLOUD1234567890ABCDEF"
	unrelated := filepath.Join(root, "documents", "测试.tmp_content.partial")
	if err := os.WriteFile(unrelated, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudSKU: sku, CloudState: model.DeliverySent}
	if err := app.AbandonCloudDownload(b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("title-only partial was removed despite no SKU/book ID match: %v", err)
	}
}

func TestAbandonCloudDownloadReadDirErrorKeepsLedger(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "CLOUD1234567890ABCDEF"
	if err := app.saveDelivery(model.Delivery{BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku}); err != nil {
		t.Fatal(err)
	}
	docs := filepath.Join(root, "documents")
	if err := os.RemoveAll(docs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docs, []byte("not-a-dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudSKU: sku, CloudState: model.DeliverySent}
	if err := app.AbandonCloudDownload(b); err == nil {
		t.Fatal("expected abandon to fail when documents cannot be read")
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.State != model.DeliverySent {
		t.Fatalf("ledger state changed after failed cleanup: %#v ok=%v", d, ok)
	}
	if b.CloudState != model.DeliverySent {
		t.Fatalf("book cloud state changed after failed cleanup: %#v", b)
	}
}

func TestReconcileKindleKeepsCloudCopyWhenTargetVanished(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	usb := filepath.Join(docs, "测试.azw3")
	alias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(usb, []byte("usb-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alias, []byte("cloud-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: usb, AliasPaths: []string{alias}}
	dups := app.KindleDuplicates([]*model.Book{b})
	if len(dups) != 1 {
		t.Fatalf("duplicates = %#v", dups)
	}
	if err := os.Remove(usb); err != nil {
		t.Fatal(err)
	}
	if err := app.ReconcileKindle(context.Background(), dups, map[string]model.Transport{b.BookID: model.TransportUSB}); err == nil {
		t.Fatal("expected reconcile to refuse when the retained target vanished")
	}
	if _, err := os.Stat(alias); err != nil {
		t.Fatalf("cloud copy was deleted despite a missing target: %v", err)
	}
}

func TestReconcileKindlePreservesPurchasedASIN(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	usb := filepath.Join(docs, "测试.azw3")
	alias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	purchased := filepath.Join(docs, "测试_B012345678.azw3")
	for path, body := range map[string]string{usb: "usb-copy", alias: "cloud-copy", purchased: "purchased"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b := &model.Book{BookID: "b1", Title: "测试", Shelf: usb, AliasPaths: []string{alias, purchased}}
	dups := app.KindleDuplicates([]*model.Book{b})
	if len(dups) != 1 {
		t.Fatalf("duplicates = %#v", dups)
	}
	if err := app.ReconcileKindle(context.Background(), dups, map[string]model.Transport{b.BookID: model.TransportUSB}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(purchased); err != nil {
		t.Fatalf("purchased ASIN file was removed: %v", err)
	}
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		t.Fatal("cloud alias survived reconcile")
	}
}

func TestMergeSidecarFailureKeepsSource(t *testing.T) {
	dir := t.TempDir()
	srcBook := filepath.Join(dir, "cloud.azw3")
	dstBook := filepath.Join(dir, "usb.azw3")
	srcSidecar := sdrPath(srcBook)
	dstSidecar := sdrPath(dstBook)
	if err := os.MkdirAll(srcSidecar, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(srcSidecar, "pos.azw3f")
	if err := os.WriteFile(src, []byte("pos"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(src, future, future); err != nil {
		t.Fatal(err)
	}
	// A non-empty directory at the destination file path makes replaceFile
	// fail: rename cannot replace a directory and remove cannot empty it.
	blocked := filepath.Join(dstSidecar, "pos.azw3f")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mergeSidecar(srcBook, dstBook); err == nil {
		t.Fatal("expected mergeSidecar to fail")
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source position file was lost: %v", err)
	}
}

func TestNormalizeCloudOnlyPreservesPurchasedASIN(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	cloudAlias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	purchased := filepath.Join(docs, "测试_B012345678.azw3")
	if err := os.WriteFile(cloudAlias, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(purchased, []byte("purchased"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", AliasPaths: []string{cloudAlias, purchased}}
	app.NormalizeCloudCopies(context.Background(), []*model.Book{b})
	if _, err := os.Stat(purchased); err != nil {
		t.Fatalf("purchased ASIN file was removed: %v", err)
	}
	if _, err := os.Stat(cloudAlias); !os.IsNotExist(err) {
		t.Fatal("cloud alias was not renamed")
	}
	if want := filepath.Join(docs, "测试.azw3"); b.Shelf != want {
		t.Fatalf("shelf = %q, want %q", b.Shelf, want)
	}
}

func TestNormalizeCloudOnlyDoesNotOverwriteDifferentTarget(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	usb := filepath.Join(docs, "测试.azw3")
	cloudAlias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(usb, []byte("usb-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cloudAlias, []byte("cloud-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", AliasPaths: []string{cloudAlias}}
	app.NormalizeCloudCopies(context.Background(), []*model.Book{b})
	if data, err := os.ReadFile(usb); err != nil || string(data) != "usb-copy" {
		t.Fatalf("usb target was overwritten: %q err=%v", data, err)
	}
	if data, err := os.ReadFile(cloudAlias); err != nil || string(data) != "cloud-copy" {
		t.Fatalf("cloud alias should remain for manual merge: %q err=%v", data, err)
	}
	if b.Shelf != "" || b.Status != "云端副本待合并" {
		t.Fatalf("book state = %#v", b)
	}
}

func TestNormalizeCloudOnlyAdoptsIdenticalTarget(t *testing.T) {
	app, root, _ := newTestApp(t)
	docs := filepath.Join(root, "documents")
	usb := filepath.Join(docs, "测试.azw3")
	cloudAlias := filepath.Join(docs, "测试_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456.azw3")
	if err := os.WriteFile(usb, []byte("same-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cloudAlias, []byte("same-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", AliasPaths: []string{cloudAlias}}
	app.NormalizeCloudCopies(context.Background(), []*model.Book{b})
	if _, err := os.Stat(cloudAlias); !os.IsNotExist(err) {
		t.Fatal("identical cloud alias was not removed")
	}
	if data, err := os.ReadFile(usb); err != nil || string(data) != "same-copy" {
		t.Fatalf("usb target changed: %q err=%v", data, err)
	}
	if b.Shelf != usb {
		t.Fatalf("shelf = %q, want %q", b.Shelf, usb)
	}
}

func TestMarkUSBDeliveredDoesNotHashShelf(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.WriteFile(shelf, []byte("usb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.MarkUSBDelivered(&model.Book{BookID: "b1", Title: "测试", Shelf: shelf}); err != nil {
		t.Fatal(err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportUSB)
	if !ok || d.ContentHash != "" {
		t.Fatalf("USB delivery still hashes the shelf file: %#v ok=%v", d, ok)
	}
}

func TestAttachDeliveriesFindsLowerCaseSKU(t *testing.T) {
	app, root, _ := newTestApp(t)
	sku := "CLOUD1234567890ABCDEF"
	path := filepath.Join(root, "documents", "测试_"+strings.ToLower(sku)+".azw3")
	if err := os.WriteFile(path, []byte("cloud"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: sku,
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试"}
	app.attachDeliveries([]*model.Book{b})
	if len(b.AliasPaths) != 1 || b.AliasPaths[0] != path {
		t.Fatalf("lower-case SKU alias not indexed: %#v", b.AliasPaths)
	}
	if b.CloudPath != path {
		t.Fatalf("lower-case SKU not recognized as cloud copy: %q", b.CloudPath)
	}
}

func TestMoveOrCopyDoesNotOverwriteDestination(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.azw3")
	dst := filepath.Join(dir, "target.azw3")
	if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := moveOrCopy(src, dst); err == nil {
		t.Fatal("moveOrCopy overwrote an existing destination")
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "existing" {
		t.Fatalf("destination changed: %q err=%v", data, err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source was removed after failed move: %v", err)
	}
}

func TestMergeSidecarCopiesFATTie(t *testing.T) {
	dir := t.TempDir()
	srcBook := filepath.Join(dir, "cloud.azw3")
	dstBook := filepath.Join(dir, "usb.azw3")
	src := sdrPath(srcBook)
	dst := sdrPath(dstBook)
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "pos"), []byte("cloud-position"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "pos"), []byte("usb-position"), 0o644); err != nil {
		t.Fatal(err)
	}
	// FAT/exFAT rounds both writes into the same 2-second bucket.
	same := time.Now().Add(-time.Minute)
	for _, p := range []string{filepath.Join(src, "pos"), filepath.Join(dst, "pos")} {
		if err := os.Chtimes(p, same, same); err != nil {
			t.Fatal(err)
		}
	}
	if err := mergeSidecar(srcBook, dstBook); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "pos")); err != nil || string(data) != "cloud-position" {
		t.Fatalf("FAT tie dropped the cloud position: %q err=%v", data, err)
	}
}

func TestAbandonCloudDownloadRequiresBookIDBoundary(t *testing.T) {
	app, root, _ := newTestApp(t)
	unrelated := filepath.Join(root, "documents", "otherab1.tmp_content.partial")
	if err := os.WriteFile(unrelated, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试"}
	if err := app.AbandonCloudDownload(b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("short book ID matched inside another token: %v", err)
	}
}

func TestSaveNotesCacheJSONFailureDoesNotVetoSQLite(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "vid"}}
	if err := os.MkdirAll(app.Paths.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app.Paths.StateDir, "annotations"), []byte("blocked"), 0o644); err != nil {
		t.Fatal(err)
	}
	anns := []model.Annotation{{Key: "k1", Text: "高亮"}}
	if err := app.saveNotesCache("b1", noteKindMine, anns); err != nil {
		t.Fatalf("JSON mirror failure must not veto SQLite: %v", err)
	}
	got, err := app.loadNotesCache("b1", noteKindMine)
	if err != nil || len(got) != 1 || got[0].Key != "k1" {
		t.Fatalf("SQLite row missing after JSON failure: %#v err=%v", got, err)
	}
}

func TestFileHashHonorsCanceledContext(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "large.bin")
	if err := os.WriteFile(path, make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fileHash(ctx, path); err == nil {
		t.Fatal("canceled context still hashed the file")
	}
}

func markerMode(path string) (os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

func TestAcknowledgeContentNoticePreservesOtherEntries(t *testing.T) {
	app, _, _ := newTestApp(t)
	reusedPath := filepath.Join(app.Paths.StateDir, "content-reused.json")
	changedPath := filepath.Join(app.Paths.StateDir, "content-changed.json")
	if err := app.updateStateMarkerFile(reusedPath, func(all map[string]any) {
		all["b1"] = map[string]any{"target": "KINDLE"}
		all["b2"] = map[string]any{"target": "KINDLE"}
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.updateStateMarkerFile(changedPath, func(all map[string]any) {
		all["b1"] = map[string]any{"target": "KINDLE"}
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.AcknowledgeContentNotice("b1", "reused"); err != nil {
		t.Fatal(err)
	}
	reused := state.Load(reusedPath, map[string]any{})
	if _, ok := reused["b1"]; ok || reused["b2"] == nil {
		t.Fatalf("reused marker after ack = %#v", reused)
	}
	if changed := state.Load(changedPath, map[string]any{}); changed["b1"] == nil {
		t.Fatalf("changed marker was touched: %#v", changed)
	}
	if runtime.GOOS != "windows" {
		if mode, err := markerMode(reusedPath); err != nil || mode != 0o600 {
			t.Fatalf("ack marker mode = %o err=%v", mode, err)
		}
	}
	if err := app.AcknowledgeContentNotice("b1", "reused"); err != nil {
		t.Fatalf("ack must be idempotent: %v", err)
	}
	if err := app.AcknowledgeContentNotice("b1", "unknown"); err == nil {
		t.Fatal("invalid kind must fail")
	}
	if err := app.AcknowledgeContentNotice("", "reused"); err == nil {
		t.Fatal("empty book ID must fail")
	}
}

func TestAcknowledgeContentNoticeConcurrentWriters(t *testing.T) {
	app, _, _ := newTestApp(t)
	reusedPath := filepath.Join(app.Paths.StateDir, "content-reused.json")
	if err := app.updateStateMarkerFile(reusedPath, func(all map[string]any) {
		all["b1"] = map[string]any{"target": "KINDLE"}
		all["keep"] = map[string]any{"target": "KINDLE"}
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = app.AcknowledgeContentNotice("b1", "reused")
			_ = app.updateStateMarkerFile(reusedPath, func(all map[string]any) {
				all["live"] = map[string]any{"target": "KINDLE"}
			})
		}()
	}
	wg.Wait()
	markers := state.Load(reusedPath, map[string]any{})
	if _, ok := markers["b1"]; ok || markers["keep"] == nil || markers["live"] == nil {
		t.Fatalf("concurrent marker state = %#v", markers)
	}
}

func TestDeleteKindleClosesAllAccountRows(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.SetRoot("")
	for _, account := range []string{"account-a", "account-b"} {
		app.Session = &weread.Session{Tokens: &weread.Tokens{VID: account}}
		for _, transport := range []model.Transport{model.TransportUSB, model.TransportCloud} {
			if err := app.saveDelivery(model.Delivery{
				BookID: "b1", Transport: transport, State: model.DeliverySent,
				SKU: "SKU-" + account, USBPath: account + ".azw3", CloudPath: account + ".azw3",
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.DeleteKindle(&model.Book{BookID: "b1", Title: "测试"}); err != nil {
		t.Fatal(err)
	}
	store := app.cacheDB()
	for _, account := range []string{"account-a", "account-b"} {
		for _, transport := range []model.Transport{model.TransportUSB, model.TransportCloud} {
			d, ok, err := store.LoadDelivery(account, "b1", transport)
			if err != nil || !ok || d.State != model.DeliveryDeleted {
				t.Fatalf("row %s/%s = %#v ok=%v err=%v", account, transport, d, ok, err)
			}
		}
	}
}

func TestSendCloudSerializesConcurrentSends(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "CLOUDSKU0123456789ABCDEF"}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	fake.onSend = func() {
		once.Do(func() { close(entered) })
		<-release
	}
	app.cloudOverride = fake
	makeBook := func() *model.Book {
		return &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	}
	errs := make(chan error, 2)
	go func() {
		_, err := app.SendCloud(context.Background(), makeBook(), nil)
		errs <- err
	}()
	<-entered
	go func() {
		_, err := app.SendCloud(context.Background(), makeBook(), nil)
		errs <- err
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if fake.sent != 1 {
		t.Fatalf("concurrent SendCloud uploaded %d times", fake.sent)
	}
}

func TestSendCloudMergedRowDoesNotClaimCloudSend(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	hash, err := fileHash(context.Background(), epub)
	if err != nil {
		t.Fatal(err)
	}
	key := deliveryKeyFromMetadata(filepath.Dir(epub), "b1", deliveryContentHash(context.Background(), filepath.Dir(epub), hash))
	if key == "" {
		t.Fatal("key unavailable")
	}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryMerged,
		SKU: "OLDSKU", Target: "KINDLE", ContentKey: key,
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeCloudSender{authorized: true}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	got, err := app.SendCloud(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("merged row was uploaded: %d", fake.sent)
	}
	if got.Transport != model.TransportUSB || got.CloudState != model.DeliveryMerged || got.Status == "已发送云端" {
		t.Fatalf("merged status = transport=%q cloud=%q status=%q", got.Transport, got.CloudState, got.Status)
	}
}

func TestSendCloudStoresContentKeyAndHistory(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "CLOUDSKU0123456789ABCDEF"}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || !strings.HasPrefix(d.ContentKey, "v2:") {
		t.Fatalf("content key = %#v ok=%v", d, ok)
	}
	history, err := app.cacheDB().ListDeliveryHistory(app.accountVID(), "b1", model.TransportCloud)
	if err != nil || len(history) != 1 || history[0].ContentKey != d.ContentKey || history[0].SKU != fake.sku {
		t.Fatalf("history = %#v err=%v", history, err)
	}
}

func TestSendCloudLegacyRowReusesContent(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true}
	app.cloudOverride = fake
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		SKU: "OLDSKU", Target: "KINDLE", ContentHash: "oldhash",
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("legacy row was resent: %d", fake.sent)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || d.ContentKey == "" || d.SKU != "OLDSKU" {
		t.Fatalf("legacy row not upgraded: %#v ok=%v", d, ok)
	}
	history, err := app.cacheDB().ListDeliveryHistory(app.accountVID(), "b1", model.TransportCloud)
	if err != nil || len(history) != 1 || history[0].ContentKey != d.ContentKey {
		t.Fatalf("legacy history = %#v err=%v", history, err)
	}
	markerPath := filepath.Join(app.Paths.StateDir, "content-reused.json")
	markers := state.Load(markerPath, map[string]any{})
	rec, _ := markers["b1"].(map[string]any)
	if rec == nil || rec["oldHash"] != "oldhash" || rec["newHash"] == "" || rec["target"] != "KINDLE" {
		t.Fatalf("content-reused marker = %#v", markers)
	}
	if runtime.GOOS != "windows" {
		if mode, err := markerMode(markerPath); err != nil || mode != 0o600 {
			t.Fatalf("marker mode = %o err=%v", mode, err)
		}
	}
}

func TestSendCloudLegacyV1KeyReusesContentOnce(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true}
	app.cloudOverride = fake
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		SKU: "OLDSKU", Target: "KINDLE", ContentHash: "oldhash", ContentKey: "v1:old",
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("v1 row was resent: %d", fake.sent)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || !strings.HasPrefix(d.ContentKey, "v2:") {
		t.Fatalf("v1 row not upgraded: %#v ok=%v", d, ok)
	}
	markerPath := filepath.Join(app.Paths.StateDir, "content-reused.json")
	if markers := state.Load(markerPath, map[string]any{}); markers["b1"] == nil {
		t.Fatalf("content-reused marker missing: %#v", markers)
	}
	// The second click is a normal v2 idempotent success, still no upload.
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("v2 row was resent: %d", fake.sent)
	}
}

func TestSendCloudV2KeyIncludesBaseBodyHash(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	base := filepath.Join(filepath.Dir(epub), "base.epub")
	if err := os.WriteFile(base, []byte("body-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "OLDSKU0123456789ABCDEF"}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	first, _ := testDelivery(t, app, "b1", model.TransportCloud)
	if !strings.HasPrefix(first.ContentKey, "v2:") {
		t.Fatalf("first key = %q", first.ContentKey)
	}
	if err := os.WriteFile(base, []byte("body-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake.sku = "NEWSKU0123456789ABCDEFG"
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 2 {
		t.Fatalf("base body change was not sent: %d", fake.sent)
	}
	second, _ := testDelivery(t, app, "b1", model.TransportCloud)
	if second.ContentKey == first.ContentKey || !strings.HasPrefix(second.ContentKey, "v2:") {
		t.Fatalf("base hash not in key: first=%q second=%q", first.ContentKey, second.ContentKey)
	}
}

func TestSendCloudLegacyFallsBackToEPUBHash(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	app.Session = nil
	// The fixture has generator version but no note_hash, so no note key can
	// be derived without pulling/building.
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true}
	app.cloudOverride = fake
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		SKU: "OLDSKU", Target: "KINDLE", ContentHash: "oldhash",
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("legacy row was resent: %d", fake.sent)
	}
	d, ok := testDelivery(t, app, "b1", model.TransportCloud)
	if !ok || !strings.HasPrefix(d.ContentKey, "v2:") {
		t.Fatalf("hash fallback key = %#v ok=%v", d, ok)
	}
}

func TestSendCloudContentChangeWarnsAndKeepsHistory(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true, sku: "OLDSKU0123456789ABCDEF"}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	first, _ := testDelivery(t, app, "b1", model.TransportCloud)
	if first.ContentKey == "" {
		t.Fatal("first send missing content key")
	}
	// New note text changes the logical payload even though the cached EPUB
	// bytes are not re-fetched in this test.
	if err := app.saveNotesCache("b1", noteKindMine, []model.Annotation{{Key: "k1", Text: "新笔记"}}); err != nil {
		t.Fatal(err)
	}
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	fake.sku = "NEWSKU0123456789ABCDEFG"
	before := fake.sent
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != before+1 {
		t.Fatalf("changed content was not sent: before=%d after=%d", before, fake.sent)
	}
	second, _ := testDelivery(t, app, "b1", model.TransportCloud)
	if second.ContentKey == "" || second.ContentKey == first.ContentKey || second.SKU != fake.sku {
		t.Fatalf("second delivery = %#v first key=%q", second, first.ContentKey)
	}
	history, err := app.cacheDB().ListDeliveryHistory(app.accountVID(), "b1", model.TransportCloud)
	if err != nil || len(history) != 2 {
		t.Fatalf("history len = %d err=%v (%#v)", len(history), err, history)
	}
	keys := map[string]bool{}
	for _, h := range history {
		keys[h.ContentKey] = true
	}
	if !keys[first.ContentKey] || !keys[second.ContentKey] {
		t.Fatalf("old version not retained: %#v", history)
	}
	markerPath := filepath.Join(app.Paths.StateDir, "content-changed.json")
	markers := state.Load(markerPath, map[string]any{})
	rec, _ := markers["b1"].(map[string]any)
	if rec == nil || rec["oldSKU"] != first.SKU || rec["newSKU"] != second.SKU || rec["target"] != "KINDLE" {
		t.Fatalf("content-changed marker = %#v", markers)
	}
	if runtime.GOOS != "windows" {
		if mode, err := markerMode(markerPath); err != nil || mode != 0o600 {
			t.Fatalf("marker mode = %o err=%v", mode, err)
		}
	}
}

func TestCloudEligibilityUsesAnyAccountScope(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-a"}}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: "SKU",
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b2", Transport: model.TransportUSB, State: model.DeliverySent, USBPath: "missing.azw3",
	}); err != nil {
		t.Fatal(err)
	}
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-b"}}
	if err := app.CloudEligible(&model.Book{BookID: "b1", Title: "测试"}); err == nil {
		t.Fatal("cloud row from another account was ignored")
	}
	if err := app.CloudEligible(&model.Book{BookID: "b2", Title: "测试2"}); err == nil {
		t.Fatal("USB row from another account was ignored")
	}
	app.AttachKindle(root, false)
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-b"}}
	if err := app.USBEligibleForWrite(&model.Book{BookID: "b1", Title: "测试"}); err == nil {
		t.Fatal("USB write ignored cloud row from another account")
	}
}

func TestUSBEligibleResetsOtherAccountDownloadedRow(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-a"}}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDownloaded, SKU: "SKU",
	}); err != nil {
		t.Fatal(err)
	}
	app.AttachKindle(root, false)
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-b"}}
	if err := app.USBEligibleForWrite(&model.Book{BookID: "b1", Title: "测试"}); err != nil {
		t.Fatal(err)
	}
	store := app.cacheDB()
	old, ok, err := store.LoadDelivery("account-a", "b1", model.TransportCloud)
	if err != nil || !ok || old.State != model.DeliveryDeleted {
		t.Fatalf("other-account row not reset: %#v ok=%v err=%v", old, ok, err)
	}
	if _, ok, _ := store.LoadDelivery("account-b", "b1", model.TransportCloud); ok {
		t.Fatal("reset leaked into the current account")
	}
}

func TestCloudEligiblePrefersActiveOverNewerDeleted(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.SetRoot("")
	now := time.Now().Unix()
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-a"}}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		Target: "KINDLE", SKU: "ACTIVE", UpdatedAt: now - 100,
	}); err != nil {
		t.Fatal(err)
	}
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-b"}}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliveryDeleted,
		Target: "KINDLE", SKU: "DELETED", UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.CloudEligible(&model.Book{BookID: "b1", Title: "测试"}); err == nil {
		t.Fatal("newer Deleted row hid an active cloud delivery")
	}
}

func TestSendCloudUsesAnyAccountLedger(t *testing.T) {
	app, _, epub := newTestApp(t)
	app.SetRoot("")
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-a"}}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent,
		SKU: "OLDSKU", Target: "KINDLE", ContentHash: "oldhash",
	}); err != nil {
		t.Fatal(err)
	}
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-b"}}
	markTestEPUBCurrent(t, app, filepath.Dir(epub))
	t.Setenv("INKBRIDGE_KINDLE_TARGET", "KINDLE")
	fake := &fakeCloudSender{authorized: true}
	app.cloudOverride = fake
	b := &model.Book{BookID: "b1", Title: "测试", Author: "作者", EPUBPath: epub, CacheDir: filepath.Dir(epub)}
	if _, err := app.SendCloud(context.Background(), b, nil); err != nil {
		t.Fatal(err)
	}
	if fake.sent != 0 {
		t.Fatalf("legacy row from another account was resent: %d", fake.sent)
	}
	d, ok, err := app.deliveryAnyAccount("b1", model.TransportCloud, "KINDLE")
	if err != nil || !ok || d.Account != "account-a" || d.ContentKey == "" {
		t.Fatalf("cross-account row not upgraded: %#v ok=%v err=%v", d, ok, err)
	}
}

func TestNoDeviceErrorsAskToReconnect(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.SetRoot("")
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportUSB, State: model.DeliverySent,
		USBPath: filepath.Join(root, "documents", "missing.azw3"),
	}); err != nil {
		t.Fatal(err)
	}
	err := app.CloudEligible(&model.Book{BookID: "b1", Title: "测试"})
	if err == nil || !strings.Contains(err.Error(), "连接 Kindle 对账") {
		t.Fatalf("cloud gate error = %v", err)
	}
	if err := app.USBEligibleForWrite(&model.Book{BookID: "b1", Title: "测试"}); err == nil || !strings.Contains(err.Error(), "连接 Kindle 对账") {
		t.Fatalf("USB gate error = %v", err)
	}
}

func TestUSBEligibleAndMarkSurviveLedgerUnavailable(t *testing.T) {
	app, root, _ := newTestApp(t)
	app.AttachKindle(root, false)
	app.mu.Lock()
	app.cacheClosed = true
	app.mu.Unlock()
	b := &model.Book{BookID: "b1", Title: "测试"}
	if err := app.USBEligibleForWrite(b); err != nil {
		t.Fatalf("USB write blocked by unavailable ledger: %v", err)
	}
	b.Shelf = filepath.Join(root, "documents", "测试.azw3")
	if err := app.MarkUSBDelivered(b); err != nil {
		t.Fatalf("post-copy ledger failure must be advisory: %v", err)
	}
}

func TestLegacyShelfSizeBackfillsUSBRow(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.State["books"] = map[string]any{
		"b1": map[string]any{"shelf_size": float64(42)},
	}
	app.attachDeliveries([]*model.Book{{BookID: "b1", Title: "测试"}})
	d, ok := testDelivery(t, app, "b1", model.TransportUSB)
	if !ok || d.State != model.DeliverySent {
		t.Fatalf("legacy USB row = %#v ok=%v", d, ok)
	}
}

func TestSupportedSourceFormat(t *testing.T) {
	for _, format := range []string{"", "epub", "EPUB", "txt", "azw3"} {
		if !supportedSourceFormat(format) {
			t.Fatalf("%q rejected", format)
		}
	}
	for _, format := range []string{"pdf", "mobi", "kfx"} {
		if supportedSourceFormat(format) {
			t.Fatalf("%q accepted", format)
		}
	}
}

func TestReplaceCloudCopyRequiresSentAndRecordsSKU(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.SetRoot("")
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: "OLDSKU",
		Target: "KINDLE",
	}); err != nil {
		t.Fatal(err)
	}
	b := &model.Book{BookID: "b1", Title: "测试", CloudState: model.DeliverySent}
	if err := app.ReplaceCloudCopy(b); err != nil {
		t.Fatal(err)
	}
	marker := state.Load(filepath.Join(app.Paths.StateDir, "cloud-replaced-b1.json"), map[string]any{})
	if marker["sku"] != "OLDSKU" {
		t.Fatalf("replacement marker = %#v", marker)
	}
	if d, ok := testDelivery(t, app, "b1", model.TransportCloud); !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("cloud row = %#v ok=%v", d, ok)
	}
	if err := app.ReplaceCloudCopy(b); err == nil {
		t.Fatal("second replacement should require a fresh Sent row")
	}
}

func TestBackfillDoesNotResurrectUSBDelete(t *testing.T) {
	app, root, _ := newTestApp(t)
	shelf := filepath.Join(root, "documents", "测试.azw3")
	if err := os.MkdirAll(filepath.Dir(shelf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shelf, []byte("book"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportUSB, State: model.DeliveryDeleted,
	}); err != nil {
		t.Fatal(err)
	}
	app.attachDeliveries([]*model.Book{{BookID: "b1", Title: "测试", Shelf: shelf}})
	if d, ok := testDelivery(t, app, "b1", model.TransportUSB); !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("tombstone resurrected: %#v ok=%v", d, ok)
	}
}

func TestReplaceCloudCopyClosesForeignAccountRow(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.SetRoot("")
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-a"}}
	if err := app.saveDelivery(model.Delivery{
		BookID: "b1", Transport: model.TransportCloud, State: model.DeliverySent, SKU: "OLDSKU",
	}); err != nil {
		t.Fatal(err)
	}
	app.Session = &weread.Session{Tokens: &weread.Tokens{VID: "account-b"}}
	if err := app.ReplaceCloudCopy(&model.Book{BookID: "b1", Title: "测试", CloudState: model.DeliverySent}); err != nil {
		t.Fatal(err)
	}
	store := app.cacheDB()
	d, ok, err := store.LoadDelivery("account-a", "b1", model.TransportCloud)
	if err != nil || !ok || d.State != model.DeliveryDeleted {
		t.Fatalf("foreign row = %#v ok=%v err=%v", d, ok, err)
	}
}
