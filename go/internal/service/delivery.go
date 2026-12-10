package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/cloud"
	"github.com/robinhoo1973/InkBridge/go/internal/convert"
	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/library"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/state"
)

// CloudSender is the small surface the service needs from Amazon Send to
// Kindle. Tests inject a fake; production uses internal/cloud.Sender.
type CloudSender interface {
	Authorized() bool
	Devices(context.Context) ([]cloud.Device, error)
	SendFile(ctx context.Context, path, title, author, target string) (string, error)
}

type cloudAuthSession struct {
	verifier string
	url      string
}

// CloudAuthorized reports whether a usable Send to Kindle credential exists.
func (a *App) CloudAuthorized() bool {
	return a.cloudSender().Authorized()
}

// StartCloudAuth creates a one-time Amazon sign-in URL. The verifier stays in
// memory; nothing secret is written until the user returns the redirect URL.
func (a *App) StartCloudAuth() (string, error) {
	auth, err := cloud.StartAuth()
	if err != nil {
		return "", err
	}
	a.cloudMu.Lock()
	a.cloudAuth = &cloudAuthSession{verifier: auth.Verifier, url: auth.URL}
	a.cloudMu.Unlock()
	return auth.URL, nil
}

// FinishCloudAuth exchanges the browser redirect for a device credential.
func (a *App) FinishCloudAuth(ctx context.Context, redirect string) error {
	a.cloudMu.Lock()
	session := a.cloudAuth
	a.cloudMu.Unlock()
	if session == nil {
		return fmt.Errorf("授权会话已失效，请重新生成登录链接")
	}
	err := cloud.FinishAuth(ctx, &cloud.Auth{Verifier: session.verifier, URL: session.url}, redirect, a.cloudConfig())
	if err == nil {
		a.cloudMu.Lock()
		a.cloudAuth = nil
		a.cloudMu.Unlock()
	}
	return err
}

// CloudDevices lists Amazon devices for the target picker.
func (a *App) CloudDevices(ctx context.Context) ([]cloud.Device, error) {
	return a.cloudSender().Devices(ctx)
}

// CloudAccount returns the persisted, non-secret Amazon identity.
func (a *App) CloudAccount() (cloud.AccountInfo, error) {
	return cloud.New(a.cloudConfig()).Account()
}

// SetCloudTarget persists a Kindle serial/name substring in app state.
func (a *App) SetCloudTarget(target string) error {
	target = strings.TrimSpace(target)
	a.stateMu.Lock()
	if a.State == nil {
		a.State = map[string]any{}
	}
	a.State["cloud_target"] = target
	err := a.saveStateLocked()
	a.stateMu.Unlock()
	return err
}

func (a *App) cloudTarget() string {
	if target := strings.TrimSpace(os.Getenv("INKBRIDGE_KINDLE_TARGET")); target != "" {
		return target
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.State == nil {
		return ""
	}
	target, _ := a.State["cloud_target"].(string)
	return strings.TrimSpace(target)
}

func (a *App) cloudConfig() cloud.Config {
	return cloud.Config{
		CredentialPath: cloud.DefaultCredentialPath(),
		Target:         a.cloudTarget(),
	}
}

func (a *App) cloudSender() CloudSender {
	if a.cloudOverride != nil {
		return a.cloudOverride
	}
	return cloud.New(a.cloudConfig())
}

// CloudEligible enforces the two-path rule: a book already supplied by USB
// must never also be sent to Amazon; cloud delivery is only allowed while no
// Kindle is mounted.
// isRegularFile reports a non-empty, non-directory path. Delivery gates use
// this instead of a local closure so every caller makes the same stat test.
func isRegularFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

var errLedgerUnavailable = errors.New("投递账本不可用")

func ledgerUnavailable(err error) bool { return errors.Is(err, errLedgerUnavailable) }

func (a *App) CloudEligible(b *model.Book) error {
	if b == nil {
		return fmt.Errorf("没有选中书籍")
	}
	if root := a.RootPath(); root != "" {
		return fmt.Errorf("Kindle 已连接，请使用 USB 链路；云端发送仅在未连接 Kindle 时可用")
	}
	// Cloud sending is only reachable while no Kindle is mounted. Without the
	// device, a missing path proves nothing: treating it as stale reopened the
	// duplicate path for a book whose USB copy was simply unplugged. Trust the
	// ledger and fail closed until USB is reconnected and reconciled.
	if d, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportUSB, ""); err != nil {
		if !ledgerUnavailable(err) {
			return err
		}
		// D5: without SQLite, state.json shelf_size is still durable evidence.
		if a.legacyUSBEvidence(b.BookID) {
			return fmt.Errorf("《%s》已通过 USB 下载到 Kindle；请连接 Kindle 对账后再决定发送", b.Title)
		}
	} else if ok {
		switch d.State {
		case model.DeliverySent, model.DeliveryDownloaded, model.DeliveryMerged:
			return fmt.Errorf("《%s》已通过 USB 下载到 Kindle；请连接 Kindle 对账后再决定发送", b.Title)
		}
	}
	if isRegularFile(b.Shelf) {
		return fmt.Errorf("《%s》已通过 USB 下载到 Kindle；请连接 Kindle 对账后再决定发送", b.Title)
	}
	// A Send-to-Kindle copy that is still on disk means Amazon already
	// delivered this book, even if the local ledger was lost. Purchased
	// 10-char ASIN files are warning-only and do not count here.
	cloudOnDisk := false
	for _, path := range append([]string{b.CloudPath}, b.AliasPaths...) {
		if path == "" || !isRegularFile(path) {
			continue
		}
		if path == b.CloudPath || isSendToKindleCopy(path) {
			cloudOnDisk = true
			break
		}
	}
	if d, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportCloud, ""); err != nil {
		return err
	} else if ok {
		switch d.State {
		case model.DeliveryPending, model.DeliverySent:
			return fmt.Errorf("《%s》已发送到 Kindle 云端；请等待设备下载，或连接 Kindle 对账", b.Title)
		case model.DeliveryDownloaded, model.DeliveryMerged:
			// The device is not mounted, so we cannot distinguish a deleted
			// file from an unplugged one. Require USB reconciliation.
			return fmt.Errorf("《%s》已通过云端下载到 Kindle；请连接 Kindle 对账后再发送", b.Title)
		}
	}
	if cloudOnDisk {
		return fmt.Errorf("《%s》已存在 Kindle 云端副本；请连接 Kindle 对账后再发送", b.Title)
	}
	return nil
}

// USBEligibleForWrite stops a USB copy from being created while a cloud copy
// is still pending. Without this check the cloud item could arrive later and
// produce the duplicate the user explicitly forbids.
func (a *App) USBEligibleForWrite(b *model.Book) error {
	if b == nil {
		return fmt.Errorf("没有选中书籍")
	}
	if a.RootPath() == "" {
		return fmt.Errorf("未检测到 Kindle，请连接 Kindle 对账")
	}
	// An existing shelf file is the USB copy we are repairing/converting.
	if isRegularFile(b.Shelf) {
		return nil
	}
	cloudOnDisk := false
	for _, path := range append([]string{b.CloudPath}, b.AliasPaths...) {
		if path == "" || !isRegularFile(path) {
			continue
		}
		if path == b.CloudPath || isSendToKindleCopy(path) {
			cloudOnDisk = true
			break
		}
	}
	if cloudOnDisk {
		return fmt.Errorf("《%s》已通过云端投送；请连接 Kindle 对账并完成云端副本合并", b.Title)
	}
	if d, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportCloud, ""); err != nil {
		// D2: a missing ledger must not block a first USB copy. Filesystem
		// evidence above still protects against a known cloud copy.
		if !ledgerUnavailable(err) {
			return err
		}
	} else if ok {
		switch d.State {
		case model.DeliveryPending, model.DeliverySent:
			return fmt.Errorf("《%s》已通过云端投送；请连接 Kindle 对账或完成下载合并", b.Title)
		case model.DeliveryDownloaded:
			// The delivered file is gone (removed on the device, failed
			// merge, or lost mount). Reset the actual (possibly other-account)
			// row so USB can recover instead of blocking both paths forever.
			d.State = model.DeliveryDeleted
			d.Error = "云端下载副本不存在，已自动重置"
			store := a.cacheDB()
			if store == nil {
				return fmt.Errorf("%w：缓存数据库无法打开", errLedgerUnavailable)
			}
			account := d.Account
			if account == "" {
				account = a.accountVID()
			}
			if err := store.SaveDelivery(account, d); err != nil {
				return err
			}
			b.CloudState = model.DeliveryDeleted
			b.CloudPath = ""
		}
	}
	return nil
}

// deliveryContentKey is the v2 logical payload identity. Unlike v1 it includes
// the content bytes (base EPUB hash, or the final EPUB when no base exists),
// so a WeRead chapter/body update cannot reuse an old cloud delivery.
func deliveryContentKey(bookID, noteHash, generator, format, contentHash string) string {
	bookID = strings.TrimSpace(bookID)
	contentHash = strings.TrimSpace(contentHash)
	if bookID == "" || contentHash == "" {
		return ""
	}
	noteHash = strings.TrimSpace(noteHash)
	generator = strings.TrimSpace(generator)
	if generator == "<nil>" {
		generator = ""
	}
	format = strings.TrimSpace(format)
	if format == "" {
		format = "epub"
	}
	sum := sha256.Sum256([]byte("inkbridge-content-v2\x00" + bookID + "\x00" + noteHash + "\x00" + generator + "\x00" + format + "\x00" + contentHash))
	return "v2:" + hex.EncodeToString(sum[:])
}

// deliveryContentHash prefers the reusable base EPUB (the body before the
// note appendix) and falls back to the final EPUB for old/partial caches.
func deliveryContentHash(ctx context.Context, dir, finalHash string) string {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		base := filepath.Join(dir, "base.epub")
		if info, err := os.Stat(base); err == nil && !info.IsDir() && info.Size() > 0 {
			if h, err := fileHash(ctx, base); err == nil && h != "" {
				return h
			}
		}
	}
	return finalHash
}

// deliveryKeyFromMetadata builds the v2 key from the build metadata plus the
// already-computed body hash.
func deliveryKeyFromMetadata(dir, bookID, contentHash string) string {
	meta := state.Load(filepath.Join(dir, "metadata.json"), map[string]any{})
	noteHash, _ := meta["note_hash"].(string)
	generator := fmt.Sprint(meta["generator_version"])
	format, _ := meta["format"].(string)
	return deliveryContentKey(bookID, noteHash, generator, format, contentHash)
}

// writeStateMarkerFile publishes a 0600 JSON marker atomically. Callers that
// do read/modify/write must hold stateMu (use updateStateMarkerFile).
func writeStateMarkerFile(path string, all map[string]any) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if closeErr := f.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = os.Rename(tmp, path)
	}
	if writeErr != nil {
		_ = os.Remove(tmp)
		return writeErr
	}
	return nil
}

// updateStateMarkerFile serializes one marker read/modify/write under stateMu.
func (a *App) updateStateMarkerFile(path string, mutate func(map[string]any)) error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	all := state.Load(path, map[string]any{})
	mutate(all)
	return writeStateMarkerFile(path, all)
}

// AcknowledgeContentNotice removes one book's content notice entry through the
// same stateMu/0600 atomic write path as SendCloud. GUI must call this instead
// of editing the marker file directly.
func (a *App) AcknowledgeContentNotice(bookID, kind string) error {
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		return fmt.Errorf("书籍 ID 为空")
	}
	var name string
	switch kind {
	case "reused":
		name = "content-reused.json"
	case "changed":
		name = "content-changed.json"
	default:
		return fmt.Errorf("未知内容通知类型 %q（仅支持 reused/changed）", kind)
	}
	path := filepath.Join(a.Paths.StateDir, name)
	return a.updateStateMarkerFile(path, func(all map[string]any) {
		delete(all, bookID)
	})
}

// SendCloud builds the annotated EPUB and sends it to the configured Kindle
// with NoArchive. The returned SKU is the Kindle filename suffix Amazon uses.
func (a *App) SendCloud(ctx context.Context, b *model.Book, progress func(done, total int, label string)) (*model.Book, error) {
	if b == nil {
		return nil, fmt.Errorf("没有选中书籍")
	}
	// Serialize sends inside this process. The pending-row/idempotency checks
	// and SendFile are not atomic by themselves; two clicks could both pass
	// before either writes the pending row.
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	if err := ctx.Err(); err != nil {
		return b, err
	}
	// Validate target and delivery eligibility before any build/download so a
	// rejected send never spends minutes fetching chapters.
	target := a.cloudTarget()
	if target == "" {
		return b, fmt.Errorf("未设置 Kindle 设备：请先授权并选择云端投送设备")
	}
	// v2 content_key names the logical payload including body bytes. The note
	// hash covers note edits, generator covers renderer changes, and the
	// content hash covers WeRead chapter/body changes.
	currentEPUB := func() bool {
		return b.EPUBPath != "" &&
			generatedByCurrent(filepath.Dir(b.EPUBPath)) &&
			a.noteCountsCurrent(filepath.Dir(b.EPUBPath), b)
	}
	prospectiveKey := func(contentHash string) string {
		if currentEPUB() {
			if key := deliveryKeyFromMetadata(filepath.Dir(b.EPUBPath), b.BookID, contentHash); key != "" {
				return key
			}
		}
		if a.HasSession() {
			if key := deliveryContentKey(b.BookID, a.noteHash(b.BookID), fmt.Sprint(epub.GeneratorVersion), "epub", contentHash); key != "" {
				return key
			}
		}
		return ""
	}
	delivered := func(state model.DeliveryState) bool {
		return state == model.DeliverySent || state == model.DeliveryDownloaded || state == model.DeliveryMerged
	}
	writeMarker := func(name string, rec map[string]any) {
		path := filepath.Join(a.Paths.StateDir, name)
		_ = a.updateStateMarkerFile(path, func(all map[string]any) {
			all[b.BookID] = rec
		})
	}
	// A successful upload whose 'sent' ledger write failed leaves a pending
	// row. Persist a small reconcile marker so a later click cannot resend the
	// same bytes before the ledger is repaired.
	reconcilePath := filepath.Join(a.Paths.StateDir, "cloud-reconcile.json")
	readReconcile := func() map[string]any {
		a.stateMu.Lock()
		defer a.stateMu.Unlock()
		all := state.Load(reconcilePath, map[string]any{})
		rec, _ := all[b.BookID].(map[string]any)
		return rec
	}
	writeReconcile := func(rec map[string]any) {
		_ = a.updateStateMarkerFile(reconcilePath, func(all map[string]any) {
			if rec == nil {
				delete(all, b.BookID)
			} else {
				all[b.BookID] = rec
			}
		})
	}
	reconcile := readReconcile()
	markerMatches := func(hash string) bool {
		if reconcile == nil || hash == "" {
			return false
		}
		markerHash, _ := reconcile["hash"].(string)
		markerTarget, _ := reconcile["target"].(string)
		return markerHash == hash && markerTarget == target
	}
	repairFromMarker := func(hash string) bool {
		if !markerMatches(hash) {
			return false
		}
		sku, _ := reconcile["sku"].(string)
		key, _ := reconcile["content_key"].(string)
		row := model.Delivery{
			BookID: b.BookID, Transport: model.TransportCloud, State: model.DeliverySent,
			SKU: sku, Target: target, ContentHash: hash, ContentKey: key, CloudPath: b.EPUBPath,
		}
		if err := a.saveDelivery(row); err == nil {
			if store := a.cacheDB(); store != nil {
				_ = store.SaveDeliveryHistory(a.accountVID(), row)
			}
			writeReconcile(nil)
		}
		// If the ledger is still unavailable, keep the marker and still report
		// success: Amazon already accepted this exact content/target.
		b.CloudSKU, b.CloudState, b.Transport = sku, model.DeliverySent, model.TransportCloud
		b.Status = "已发送云端"
		return true
	}
	existing, hasExisting, err := a.deliveryAnyAccount(b.BookID, model.TransportCloud, target)
	if err != nil {
		return b, err
	}
	sameTarget := hasExisting && (existing.Target == "" || existing.Target == target)
	setReused := func(row model.Delivery) {
		b.CloudSKU, b.CloudState = row.SKU, row.State
		if row.State == model.DeliveryMerged {
			b.Transport = model.TransportUSB
			b.Status = "已合并到 USB"
			return
		}
		b.Transport = model.TransportCloud
		b.Status = "已发送云端"
	}
	var preHash string
	if hasExisting && b.EPUBPath != "" {
		if h, err := fileHash(ctx, b.EPUBPath); err == nil {
			preHash = h
		}
	}
	contentDir := ""
	if b.EPUBPath != "" {
		contentDir = filepath.Dir(b.EPUBPath)
	}
	contentHash := deliveryContentHash(ctx, contentDir, preHash)
	if contentHash == "" {
		contentHash = existing.ContentHash
	}
	prospective := prospectiveKey(contentHash)
	if sameTarget && strings.HasPrefix(existing.ContentKey, "v2:") &&
		prospective != "" && existing.ContentKey == prospective && delivered(existing.State) {
		setReused(existing)
		return b, nil
	}
	// v1 and pre-key rows predate body hashing. The approved compatibility
	// policy treats the same book+target as the same content once: no upload,
	// fill a v2 key, and leave content-reused.json for the GUI.
	legacyKey := sameTarget && delivered(existing.State) &&
		(existing.ContentKey == "" ||
			strings.HasPrefix(existing.ContentKey, "v1:") ||
			strings.HasPrefix(existing.ContentKey, "hash:"))
	if legacyKey {
		newKey := prospective
		if newKey == "" && contentHash != "" {
			newKey = deliveryContentKey(b.BookID, "", "", "epub", contentHash)
		}
		if newKey == "" && existing.ContentHash != "" {
			newKey = deliveryContentKey(b.BookID, "", "", "epub", existing.ContentHash)
		}
		if newKey != "" {
			existing.ContentKey = newKey
			existing.UpdatedAt = time.Now().Unix()
			if store := a.cacheDB(); store != nil {
				if err := store.SaveDelivery(existing.Account, existing); err != nil {
					return b, fmt.Errorf("补齐旧投递 content_key 失败: %w", err)
				}
				_ = store.SaveDeliveryHistory(existing.Account, existing)
			}
		}
		newHash := preHash
		if newHash == "" {
			newHash = existing.ContentHash
		}
		writeMarker("content-reused.json", map[string]any{
			"oldHash": existing.ContentHash, "newHash": newHash,
			"target": target, "at": time.Now().Unix(),
		})
		setReused(existing)
		return b, nil
	}
	if repairFromMarker(preHash) {
		return b, nil
	}
	// A crash between the pending write and Amazon's response leaves a
	// pending row with the same bytes. Allow that exact retry; a different
	// build still cannot be sent while the old delivery is unresolved. A
	// reconcile marker also proves Amazon accepted the earlier upload.
	markerTargetMatch := false
	if reconcile != nil {
		markerTarget, _ := reconcile["target"].(string)
		markerTargetMatch = markerTarget == target
	}
	// When both hashes are known, only the exact bytes that left the pending
	// row may retry. A different build must wait for USB reconciliation
	// instead of uploading content Amazon may already have accepted (the
	// process can crash between SendFile and the 'sent' ledger write). The
	// age/marker fallback exists only for rows where no comparison is
	// possible (legacy row without a hash, or no local EPUB yet).
	comparable := preHash != "" && existing.ContentHash != ""
	retryPending := hasExisting && existing.State == model.DeliveryPending &&
		(existing.Target == "" || existing.Target == target) &&
		((comparable && existing.ContentHash == preHash) ||
			(!comparable && (time.Since(time.Unix(existing.UpdatedAt, 0)) > time.Minute ||
				markerTargetMatch)))
	contentChanged := sameTarget && strings.HasPrefix(existing.ContentKey, "v2:") &&
		prospective != "" && existing.ContentKey != prospective && delivered(existing.State)
	if retryPending {
		// A stale pending row may retry, but never alongside a USB/cloud copy.
		if root := a.RootPath(); root != "" {
			return b, fmt.Errorf("Kindle 已连接，请使用 USB 链路；云端发送仅在未连接 Kindle 时可用")
		}
		if isRegularFile(b.Shelf) {
			return b, fmt.Errorf("《%s》已通过 USB 下载到 Kindle；请连接 Kindle 对账后再发送", b.Title)
		}
		if d, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportUSB, ""); err != nil {
			return b, err
		} else if ok {
			// The device is unplugged here, so a missing USBPath is not proof
			// that the copy is gone. Trust the ledger and fail closed.
			switch d.State {
			case model.DeliverySent, model.DeliveryDownloaded, model.DeliveryMerged:
				return b, fmt.Errorf("《%s》已通过 USB 下载；请连接 Kindle 对账后再发送", b.Title)
			}
		}
		cloudOnDisk := false
		for _, path := range append([]string{b.CloudPath}, b.AliasPaths...) {
			if path == "" || !isRegularFile(path) {
				continue
			}
			if path == b.CloudPath || isSendToKindleCopy(path) {
				cloudOnDisk = true
				break
			}
		}
		if cloudOnDisk {
			return b, fmt.Errorf("《%s》已存在 Kindle 云端副本；请连接 Kindle 对账后再发送", b.Title)
		}
	} else if contentChanged {
		// A new logical payload may be uploaded even though an older one is
		// already on the device. Still enforce the two-path/no-device rules;
		// the stale SKU is reported to the GUI after the new send succeeds.
		if root := a.RootPath(); root != "" {
			return b, fmt.Errorf("Kindle 已连接，请使用 USB 链路；云端发送仅在未连接 Kindle 时可用")
		}
		if isRegularFile(b.Shelf) {
			return b, fmt.Errorf("《%s》已通过 USB 下载到 Kindle；请连接 Kindle 对账后再发送", b.Title)
		}
		if d, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportUSB, ""); err != nil {
			return b, err
		} else if ok {
			switch d.State {
			case model.DeliverySent, model.DeliveryDownloaded, model.DeliveryMerged:
				return b, fmt.Errorf("《%s》已通过 USB 下载；请连接 Kindle 对账后再发送", b.Title)
			}
		}
	} else if err := a.CloudEligible(b); err != nil {
		return b, err
	}
	if b.EPUBPath == "" || !generatedByCurrent(filepath.Dir(b.EPUBPath)) || !a.noteCountsCurrent(filepath.Dir(b.EPUBPath), b) {
		if _, err := a.Download(ctx, b, progress); err != nil {
			return b, err
		}
	}
	if b.EPUBPath == "" {
		return b, fmt.Errorf("没有可发送的 EPUB: %s", b.Title)
	}
	hash, err := fileHash(ctx, b.EPUBPath)
	if err != nil {
		return b, err
	}
	if repairFromMarker(hash) {
		return b, nil
	}
	// Re-check after a build: the same content may have become current, and
	// a target change must not inherit the old target's idempotent success.
	existing, hasExisting, err = a.deliveryAnyAccount(b.BookID, model.TransportCloud, target)
	if err != nil {
		return b, err
	}
	sameTarget = hasExisting && (existing.Target == "" || existing.Target == target)
	// The EPUB may have been rebuilt above (stale cache). Now that the final
	// bytes are known, a pending row for DIFFERENT content must not be
	// overwritten and resent: Amazon may already have accepted the earlier
	// upload if the process crashed before the 'sent' ledger write.
	if sameTarget && existing.State == model.DeliveryPending &&
		existing.ContentHash != "" && existing.ContentHash != hash {
		return b, fmt.Errorf("《%s》有未完成的云端投递且内容已变化；请连接 Kindle 对账后再发送", b.Title)
	}
	finalDir := filepath.Dir(b.EPUBPath)
	finalContentHash := deliveryContentHash(ctx, finalDir, hash)
	finalKey := deliveryKeyFromMetadata(finalDir, b.BookID, finalContentHash)
	if finalKey == "" {
		finalKey = prospectiveKey(finalContentHash)
	}
	if finalKey == "" && finalContentHash != "" {
		finalKey = deliveryContentKey(b.BookID, "", "", "epub", finalContentHash)
	}
	if sameTarget && strings.HasPrefix(existing.ContentKey, "v2:") &&
		existing.ContentKey == finalKey && delivered(existing.State) {
		setReused(existing)
		return b, nil
	}
	if sameTarget && delivered(existing.State) &&
		(existing.ContentKey == "" ||
			strings.HasPrefix(existing.ContentKey, "v1:") ||
			strings.HasPrefix(existing.ContentKey, "hash:")) {
		// A row appeared/changed between the pre-build check and this reload
		// (another process/account). Apply the legacy no-resend policy here too.
		if finalKey != "" {
			existing.ContentKey = finalKey
			existing.UpdatedAt = time.Now().Unix()
			if store := a.cacheDB(); store != nil {
				if err := store.SaveDelivery(existing.Account, existing); err != nil {
					return b, fmt.Errorf("补齐旧投递 content_key 失败: %w", err)
				}
				_ = store.SaveDeliveryHistory(existing.Account, existing)
			}
		}
		writeMarker("content-reused.json", map[string]any{
			"oldHash": existing.ContentHash, "newHash": hash,
			"target": target, "at": time.Now().Unix(),
		})
		setReused(existing)
		return b, nil
	}
	contentChanged = sameTarget && strings.HasPrefix(existing.ContentKey, "v2:") &&
		existing.ContentKey != finalKey && delivered(existing.State)
	pending := model.Delivery{
		BookID: b.BookID, Transport: model.TransportCloud, State: model.DeliveryPending,
		Target: target, ContentHash: hash, ContentKey: finalKey, CloudPath: b.EPUBPath,
	}
	if err := a.saveDelivery(pending); err != nil {
		return b, err
	}
	sku, err := a.cloudSender().SendFile(ctx, b.EPUBPath, b.Title, b.Author, target)
	if err != nil {
		pending.State = model.DeliveryFailed
		pending.Error = err.Error()
		_ = a.saveDelivery(pending)
		return b, err
	}
	pending.State = model.DeliverySent
	pending.SKU = sku
	pending.ASIN = sku
	pending.Error = ""
	// Amazon has already accepted the upload. A ledger write failure must not
	// turn this into a retryable send failure: the caller would resend and
	// create a duplicate document. Keep the success and persist a reconcile
	// marker so a later attempt repairs the ledger instead of re-uploading.
	if contentChanged {
		if store := a.cacheDB(); store != nil {
			_ = store.SaveDeliveryHistory(existing.Account, existing)
		}
	}
	if err := a.saveDelivery(pending); err != nil {
		writeReconcile(map[string]any{
			"hash": hash, "content_key": finalKey, "sku": sku, "target": target,
			"updated_at": time.Now().Unix(),
		})
	} else {
		writeReconcile(nil)
	}
	if store := a.cacheDB(); store != nil {
		_ = store.SaveDeliveryHistory(a.accountVID(), pending)
	}
	if contentChanged {
		writeMarker("content-changed.json", map[string]any{
			"oldSKU": existing.SKU, "newSKU": sku,
			"target": target, "at": time.Now().Unix(),
		})
	}
	b.CloudSKU, b.CloudState, b.Transport = sku, model.DeliverySent, model.TransportCloud
	b.Status = "已发送云端"
	return b, nil
}

// MarkUSBDelivered records a successful shelf copy. It is called after
// Convert/CopyBookToShelf, not after staging.
func (a *App) MarkUSBDelivered(b *model.Book) error {
	if b == nil || b.Shelf == "" {
		return nil
	}
	cloud, hasCloud, err := a.delivery(b.BookID, model.TransportCloud)
	if err != nil {
		if ledgerUnavailable(err) {
			return nil // the copy succeeded; ledger is advisory here (D2)
		}
		return err
	}
	// The USB row needs no content hash: USB freshness is decided from the
	// file and metadata, and hashing a multi-megabyte shelf file here stalled
	// every successful copy. Cloud rows keep their hash for send idempotency.
	d := model.Delivery{
		BookID: b.BookID, Transport: model.TransportUSB, State: model.DeliverySent,
		USBPath: b.Shelf,
	}
	if err := a.saveDelivery(d); err != nil {
		fmt.Fprintf(os.Stderr, "投递账本降级：%v\n", err)
		return nil // the copy succeeded; ledger is advisory here (D2)
	}
	// A USB copy supersedes a cloud copy only once the cloud download has
	// actually been consumed. Pending/sent uploads are still in flight, and a
	// leftover SKU file means the duplicate has not been reconciled yet.
	if hasCloud && cloud.State == model.DeliveryDownloaded {
		consumed := true
		for _, path := range append([]string{cloud.CloudPath}, b.AliasPaths...) {
			if path == "" {
				continue
			}
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				continue
			}
			if path == cloud.CloudPath || isSendToKindleCopy(path) {
				consumed = false
				break
			}
		}
		if consumed {
			cloud.State = model.DeliveryMerged
			cloud.Error = ""
			if err := a.saveDelivery(cloud); err != nil {
				return nil // the copy succeeded; ledger is advisory (D2)
			}
		}
	}
	b.Transport = model.TransportUSB
	return nil
}

// ReplaceCloudCopy verifies that the current cloud row is still Sent, records
// the old SKU in a durable replacement marker, then abandons it for a fresh
// send. It is the only force-resend path; a stale UI snapshot cannot delete a
// row that has since been merged or deleted.
func (a *App) ReplaceCloudCopy(b *model.Book) error {
	if b == nil || b.BookID == "" {
		return fmt.Errorf("没有选中书籍")
	}
	row, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportCloud, "")
	if err != nil {
		return err
	}
	if !ok || row.State != model.DeliverySent {
		return fmt.Errorf("《%s》云端状态已变化，请刷新后重试", b.Title)
	}
	sku := row.SKU
	if sku == "" {
		sku = b.CloudSKU
	}
	if sku != "" {
		marker := filepath.Join(a.Paths.StateDir, "cloud-replaced-"+b.BookID+".json")
		if err := state.Save(marker, map[string]any{
			"book_id": b.BookID, "sku": sku, "target": row.Target,
			"account": row.Account, "at": time.Now().Unix(),
			"note": "旧的已发送云端副本，强制覆盖时保留用于人工清理",
		}); err != nil {
			return fmt.Errorf("保存旧云端 SKU 记录失败: %w", err)
		}
	}
	if err := a.AbandonCloudDownload(b); err != nil {
		return err
	}
	// The validated row may belong to a previous WeRead account; Abandon only
	// reloads the current VID. Close every account's cloud row so SendCloud
	// cannot reuse a foreign Sent row and report success without uploading.
	if store := a.cacheDB(); store != nil {
		if _, err := store.MarkDeliveryDeletedAnyAccount(b.BookID, model.TransportCloud); err != nil {
			return fmt.Errorf("关闭旧云端投送记录失败: %w", err)
		}
	}
	return nil
}

// AbandonCloudDownload discards an incomplete/undesired cloud download so
// the user can replace it through USB. Partial files and their sidecars are
// removed; the ledger keeps the cloud SKU with state=deleted.
func (a *App) AbandonCloudDownload(b *model.Book) error {
	if b == nil || b.BookID == "" {
		return nil
	}
	cloudRow, hasCloudRow, err := a.delivery(b.BookID, model.TransportCloud)
	if err != nil {
		return err
	}
	root := a.RootPath()
	resetNote := "云端下载未完成，已由 USB 覆盖"
	if root != "" {
		docs := filepath.Join(root, "documents")
		entries, err := os.ReadDir(docs)
		if err != nil {
			return fmt.Errorf("读取 Kindle documents 失败: %w", err)
		}
		var errs []error
		// A partial download is identified by the ledger SKU or the WeRead
		// book ID, never by a title prefix: titles are not unique and can
		// delete another book's in-flight data.
		isIDByte := func(c byte) bool {
			return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		}
		// Short IDs are common; only match a complete token so "b1" does not
		// select another book named "...ab1...".
		containsBookID := func(name string) bool {
			if b.BookID == "" {
				return false
			}
			for from := 0; from < len(name); {
				i := strings.Index(name[from:], b.BookID)
				if i < 0 {
					return false
				}
				start := from + i
				end := start + len(b.BookID)
				beforeOK := start == 0 || !isIDByte(name[start-1])
				afterOK := end == len(name) || !isIDByte(name[end])
				if beforeOK && afterOK {
					return true
				}
				from = start + 1
			}
			return false
		}
		partialMatch := func(name string) bool {
			if !isPartialCloudFile(name) {
				return false
			}
			return (b.CloudSKU != "" && strings.Contains(strings.ToUpper(name), strings.ToUpper(b.CloudSKU))) ||
				containsBookID(name)
		}
		completeMatch := func(name string) bool {
			if b.CloudSKU == "" || !strings.Contains(strings.ToUpper(name), strings.ToUpper(b.CloudSKU)) {
				return false
			}
			switch strings.ToLower(filepath.Ext(name)) {
			case ".azw3", ".azw", ".kfx", ".mobi", ".epub":
				return true
			default:
				return false
			}
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !partialMatch(name) && !completeMatch(name) {
				continue
			}
			if err := removeWithWindowsRetry(filepath.Join(docs, name), false); err != nil && !os.IsNotExist(err) {
				errs = append(errs, fmt.Errorf("删除 %s: %w", name, err))
			}
		}
		if b.CloudSKU != "" {
			for _, alias := range b.AliasPaths {
				if alias == "" || !strings.Contains(strings.ToUpper(filepath.Base(alias)), strings.ToUpper(b.CloudSKU)) {
					continue
				}
				if err := removeWithWindowsRetry(alias, false); err != nil && !os.IsNotExist(err) {
					errs = append(errs, fmt.Errorf("删除云端副本 %s: %w", filepath.Base(alias), err))
					continue
				}
				_ = removeWithWindowsRetry(sdrPath(alias), true)
			}
		}
		if len(errs) > 0 {
			return fmt.Errorf("云端副本清理失败（已保留状态以便重试）: %w", errors.Join(errs...))
		}
		_, _ = library.CleanupOrphanSidecars(root)
	} else {
		// No device: allow a ledger-only reset so a failed/lost target cannot
		// block delivery forever. Any file on the unplugged device is left in
		// place and must be reconciled when the device returns.
		resetNote = "仅重置本地账本：未连接 Kindle，设备上的旧副本未清理"
	}
	if hasCloudRow {
		cloudRow.State = model.DeliveryDeleted
		cloudRow.Error = resetNote
		if err := a.saveDelivery(cloudRow); err != nil {
			return err
		}
	}
	b.Transport = ""
	b.CloudState = model.DeliveryDeleted
	b.CloudPath = ""
	b.AliasPaths = nil
	b.Status = "未下载"
	return nil
}

func isPartialCloudFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".tmp_content.partial") ||
		strings.HasSuffix(lower, ".partial") ||
		strings.HasSuffix(lower, ".part")
}

func (a *App) markUSBDeleted(b *model.Book) error {
	if b == nil || b.BookID == "" {
		return nil
	}
	store := a.cacheDB()
	if store == nil {
		fmt.Fprintln(os.Stderr, "投递账本降级：删除成功，但无法写入账本")
		return nil // delete already succeeded; ledger is advisory (D2)
	}
	_, _ = store.MarkDeliveryDeletedAnyAccount(b.BookID, model.TransportUSB)
	return nil
}

// CloudActive reports whether Amazon still owns a pending/sent copy. Such a
// book must not be copied through USB until the two copies are reconciled.
func (a *App) CloudActive(b *model.Book) bool {
	if b == nil {
		return false
	}
	d, ok, err := a.delivery(b.BookID, model.TransportCloud)
	return err == nil && ok && (d.State == model.DeliveryPending || d.State == model.DeliverySent || d.State == model.DeliveryDownloaded)
}

func (a *App) saveDelivery(d model.Delivery) error {
	store := a.cacheDB()
	if store == nil {
		return fmt.Errorf("%w：无法保存投递状态", errLedgerUnavailable)
	}
	d.Account = a.accountVID()
	return store.SaveDelivery(d.Account, d)
}

func (a *App) seedDelivery(d model.Delivery) error {
	store := a.cacheDB()
	if store == nil {
		return fmt.Errorf("%w：无法保存投递状态", errLedgerUnavailable)
	}
	d.Account = a.accountVID()
	return store.SaveDeliveryIfMissing(d.Account, d)
}

func (a *App) legacyUSBEvidence(bookID string) bool {
	if bookID == "" {
		return false
	}
	snapshot, _ := a.stateSnapshot()
	entries, ok := snapshot["books"].(map[string]any)
	if !ok {
		return false
	}
	entry, ok := entries[bookID].(map[string]any)
	return ok && legacyShelved(entry["shelf_size"])
}

func (a *App) delivery(bookID string, transport model.Transport) (model.Delivery, bool, error) {
	store := a.cacheDB()
	if store == nil {
		// Fail closed: an unavailable ledger must never look like "never
		// delivered", or the duplicate gates would open silently.
		return model.Delivery{}, false, fmt.Errorf("%w：缓存数据库无法打开", errLedgerUnavailable)
	}
	d, ok, err := store.LoadDelivery(a.accountVID(), bookID, transport)
	if err != nil {
		return model.Delivery{}, false, fmt.Errorf("%w：读取投递账本失败: %v", errLedgerUnavailable, err)
	}
	return d, ok, nil
}

// deliveryAnyAccount applies the same fail-closed ledger read while ignoring
// the account scope, so logging out/in cannot hide an existing device copy.
func (a *App) deliveryAnyAccount(bookID string, transport model.Transport, target string) (model.Delivery, bool, error) {
	store := a.cacheDB()
	if store == nil {
		return model.Delivery{}, false, fmt.Errorf("%w：缓存数据库无法打开", errLedgerUnavailable)
	}
	d, ok, err := store.LoadDeliveryAnyAccount(bookID, transport, target)
	if err != nil {
		return model.Delivery{}, false, fmt.Errorf("%w：读取投递账本失败: %v", errLedgerUnavailable, err)
	}
	return d, ok, nil
}

func (a *App) deliveryMap() map[string]map[model.Transport]model.Delivery {
	out := map[string]map[model.Transport]model.Delivery{}
	store := a.cacheDB()
	if store == nil {
		return out
	}
	rows, err := store.ListDeliveries(a.accountVID())
	if err != nil {
		return out
	}
	for _, d := range rows {
		if out[d.BookID] == nil {
			out[d.BookID] = map[model.Transport]model.Delivery{}
		}
		out[d.BookID][d.Transport] = d
	}
	return out
}

// attachDeliveries copies the ledger onto catalog entries and selects the
// cloud duplicate file, if any.
func (a *App) attachDeliveries(books []*model.Book) {
	rows := a.deliveryMap()
	root := a.RootPath()
	legacyUSB := map[string]bool{}
	if snapshot, _ := a.stateSnapshot(); snapshot != nil {
		if entries, ok := snapshot["books"].(map[string]any); ok {
			for id, raw := range entries {
				if entry, ok := raw.(map[string]any); ok && legacyShelved(entry["shelf_size"]) {
					legacyUSB[id] = true
				}
			}
		}
	}
	// Index documents once per catalog pass: a per-book ReadDir made large
	// libraries O(books × documents). The first file for a SKU wins, matching
	// findSKUFile's directory order.
	skuFiles := map[string]string{}
	if root != "" {
		docs := filepath.Join(root, "documents")
		if entries, err := os.ReadDir(docs); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				switch strings.ToLower(filepath.Ext(entry.Name())) {
				case ".azw3", ".azw", ".kfx", ".mobi", ".epub":
				default:
					continue
				}
				stem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
				if i := strings.LastIndexByte(stem, '_'); i > 0 {
					key := strings.ToUpper(stem[i+1:])
					if _, seen := skuFiles[key]; !seen {
						skuFiles[key] = filepath.Join(docs, entry.Name())
					}
				}
			}
		}
	}
	for _, b := range books {
		if b == nil {
			continue
		}
		hasUSB := false
		usbDeleted := false
		cloudRow, hasCloud := rows[b.BookID][model.TransportCloud]
		for _, d := range rows[b.BookID] {
			switch d.Transport {
			case model.TransportCloud:
				b.CloudSKU = d.SKU
				b.CloudState = d.State
			case model.TransportUSB:
				if d.State == model.DeliveryDeleted {
					usbDeleted = true
					b.Transport = ""
				} else {
					hasUSB = true
				}
			}
		}
		if b.CloudSKU != "" {
			if path := skuFiles[strings.ToUpper(b.CloudSKU)]; path != "" {
				b.AliasPaths = appendUnique(b.AliasPaths, path)
			}
		}
		b.CloudPath = pickCloudAlias(b)
		if hasUSB && b.Shelf != "" && b.CloudPath == "" && hasCloud &&
			cloudRow.State == model.DeliveryDownloaded {
			// The cloud download has already become the USB copy and no cloud
			// alias remains: close the cloud ledger row in the background.
			cloudRow.State = model.DeliveryMerged
			cloudRow.Error = ""
			_ = a.saveDelivery(cloudRow)
			b.CloudState = model.DeliveryMerged
		}
		switch {
		case b.Shelf != "":
			// A USB row wins after the cloud copy has been rebuilt/copied.
			// Before that, a cloud-origin file keeps its cloud marker so the
			// card can show the "needs conversion" sync dot.
			if hasUSB || b.CloudState != model.DeliveryDownloaded {
				b.Transport = model.TransportUSB
			} else {
				b.Transport = model.TransportCloud
			}
		case b.CloudPath != "":
			b.Transport = model.TransportCloud
		case b.CloudState == model.DeliverySent || b.CloudState == model.DeliveryPending:
			b.Transport = model.TransportCloud
		}
		shelfExists := false
		if b.Shelf != "" {
			if info, err := os.Stat(b.Shelf); err == nil && !info.IsDir() {
				shelfExists = true
			}
		}
		if shelfExists && !hasUSB && !usbDeleted && b.CloudState != model.DeliveryDownloaded {
			// Existing USB books predate the ledger. Record them once so the
			// cloud gate can tell a real USB delivery from a stale catalog.
			// A deleted USB row is a tombstone: never resurrect it.
			_ = a.seedDelivery(model.Delivery{
				BookID: b.BookID, Transport: model.TransportUSB, State: model.DeliverySent,
				USBPath: b.Shelf,
			})
		} else if !hasUSB && !usbDeleted && !shelfExists && legacyUSB[b.BookID] {
			// D5: the older state.json recorded a successful shelf copy.
			// With the Kindle unplugged, b.Shelf is empty; still seed the USB
			// row so cloud delivery does not create a duplicate.
			_ = a.seedDelivery(model.Delivery{
				BookID: b.BookID, Transport: model.TransportUSB, State: model.DeliverySent,
				USBPath: b.Shelf,
			})
		}
		if b.Transport == model.TransportCloud && !b.Stale && b.Status != "有更新" {
			switch b.CloudState {
			case model.DeliveryPending, model.DeliverySent:
				b.Status = "已发送云端"
			case model.DeliveryDownloaded:
				b.Status = "云端待转换"
			}
		}
	}
}

func legacyShelved(v any) bool {
	switch n := v.(type) {
	case float64:
		return n > 0
	case int:
		return n > 0
	case int64:
		return n > 0
	case string:
		return strings.TrimSpace(n) != "" && strings.TrimSpace(n) != "0"
	default:
		return false
	}
}

// findSKUFile locates the downloaded Amazon file by its Send to Kindle SKU.
// Title sanitisation can differ between WeRead and the Kindle, so the ledger's
// SKU is a more reliable key than the display title.
func findSKUFile(root, sku string) string {
	if root == "" || sku == "" {
		return ""
	}
	entries, err := os.ReadDir(filepath.Join(root, "documents"))
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".azw3", ".azw", ".kfx", ".mobi", ".epub":
		default:
			continue
		}
		stem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		// Amazon/the device may preserve the SKU in either case; filename
		// matching must not depend on the filesystem's case sensitivity.
		if strings.HasSuffix(strings.ToUpper(stem), "_"+strings.ToUpper(sku)) {
			return filepath.Join(root, "documents", entry.Name())
		}
	}
	return ""
}

func appendUnique(paths []string, path string) []string {
	for _, existing := range paths {
		if existing == path {
			return paths
		}
	}
	return append(paths, path)
}

func pickCloudAlias(b *model.Book) string {
	if b == nil || len(b.AliasPaths) == 0 {
		return ""
	}
	var best, fallback string
	var bestMod time.Time
	bestOK := false
	for _, p := range b.AliasPaths {
		if !isSendToKindleCopy(p) {
			continue
		}
		if fallback == "" || p < fallback {
			fallback = p
		}
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if !bestOK || info.ModTime().After(bestMod) {
			best, bestMod, bestOK = p, info.ModTime(), true
		}
	}
	if bestOK {
		return best
	}
	return fallback
}

// isSendToKindleCopy recognizes Amazon's Send to Kindle filename suffix,
// which is a 20+ uppercase alphanumeric content hash/SKU. A 10-character ASIN
// is a purchased book and must never be auto-merged.
func isSendToKindleCopy(path string) bool {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	i := strings.LastIndexByte(stem, '_')
	if i <= 0 {
		return false
	}
	suffix := strings.ToUpper(stem[i+1:])
	if len(suffix) < 20 {
		return false
	}
	// Uppercase first: a lower-case SKU is still our Send-to-Kindle copy, but
	// a 10-character ASIN must never be auto-merged.
	for _, r := range suffix {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// NormalizeCloudCopies migrates cloud-only files to the plain USB name. It is
// called by the GUI after a catalog scan, off the UI thread, because the
// fallback may need to rebuild an AZW3.
func (a *App) NormalizeCloudCopies(ctx context.Context, books []*model.Book) {
	a.deliveryFileMu.Lock()
	defer a.deliveryFileMu.Unlock()
	a.normalizeCloudOnly(ctx, books)
	a.attachDeliveries(books)
}

// KindleDuplicate is one book with both a USB shelf file and a cloud copy.
type KindleDuplicate struct {
	Book      *model.Book
	USBPath   string
	CloudPath string
}

// KindleDuplicates returns catalog entries that need a keep decision.
func (a *App) KindleDuplicates(books []*model.Book) []KindleDuplicate {
	var out []KindleDuplicate
	for _, b := range books {
		if b == nil || b.Shelf == "" {
			continue
		}
		cloudPath := pickCloudAlias(b)
		if cloudPath == "" {
			continue
		}
		out = append(out, KindleDuplicate{Book: b, USBPath: b.Shelf, CloudPath: cloudPath})
	}
	return out
}

// ReconcileKindle merges duplicate copies. keep maps a book ID to the copy
// the user wants to retain; the default is USB. The retained file always uses
// the plain USB name, and the other copy is deleted.
func (a *App) ReconcileKindle(ctx context.Context, dups []KindleDuplicate, keep map[string]model.Transport) error {
	for _, dup := range dups {
		if dup.Book == nil {
			continue
		}
		choice := keep[dup.Book.BookID]
		if choice == "" {
			choice = model.TransportUSB
		}
		if err := a.reconcileDuplicate(ctx, dup, choice); err != nil {
			return fmt.Errorf("%s: %w", dup.Book.Title, err)
		}
	}
	return nil
}

func (a *App) reconcileDuplicate(ctx context.Context, dup KindleDuplicate, keep model.Transport) error {
	b := dup.Book
	source := dup.CloudPath
	target := dup.USBPath
	cloudRow, _, err := a.delivery(b.BookID, model.TransportCloud)
	if err != nil {
		return err
	}
	if keep == model.TransportCloud {
		// Replace the USB bytes with the cloud copy, then give it the USB name.
		if err := replaceFile(source, target); err != nil {
			if err2 := a.regenerateShelf(ctx, b); err2 != nil {
				return fmt.Errorf("云端副本更名失败，重新生成也失败: %v / %w", err, err2)
			}
			target = b.Shelf
		}
		// The cloud sidecar is about to be removed below; merge it into the
		// retained copy on both the replace and the regenerate fallback so the
		// reading position the user chose to keep is not discarded.
		if err := mergeSidecar(source, target); err != nil {
			return fmt.Errorf("合并阅读进度失败: %w", err)
		}
		b.Shelf = target
	}
	// USB is kept (the common case): preserve the newer reading-position
	// sidecar from the cloud copy, then remove the cloud file.
	if keep == model.TransportUSB {
		if err := mergeSidecar(source, target); err != nil {
			return fmt.Errorf("合并阅读进度失败: %w", err)
		}
	}
	// Prove the retained copy exists before deleting any competing copy: the
	// file can disappear while the duplicate prompt is open.
	if info, err := os.Stat(target); err != nil {
		return fmt.Errorf("保留文件不存在: %w", err)
	} else if info.IsDir() {
		return fmt.Errorf("保留文件不是普通文件: %s", target)
	}
	if err := removeIfExists(source); err != nil {
		return fmt.Errorf("删除云端副本失败: %w", err)
	}
	_ = os.RemoveAll(sdrPath(source))
	for _, extra := range b.AliasPaths {
		if extra == source {
			continue
		}
		// Same ownership whitelist as normalizeCloudOnly: never delete a
		// 10-char purchased-ASIN file or an unrelated ASIN alias.
		mine := (b.CloudPath != "" && extra == b.CloudPath) ||
			(b.CloudSKU != "" && strings.Contains(strings.ToUpper(filepath.Base(extra)), strings.ToUpper(b.CloudSKU)))
		if !mine {
			continue
		}
		if err := removeIfExists(extra); err != nil {
			return fmt.Errorf("删除重复副本失败: %w", err)
		}
		_ = os.RemoveAll(sdrPath(extra))
	}
	cloudRow.BookID, cloudRow.Transport, cloudRow.State = b.BookID, model.TransportCloud, model.DeliveryMerged
	cloudRow.CloudPath = source
	if cloudRow.SKU == "" {
		cloudRow.SKU = skuFromPath(source)
	}
	cloudRow.Error = ""
	if err := a.saveDelivery(cloudRow); err != nil {
		return err
	}
	usb := model.Delivery{
		BookID: b.BookID, Transport: model.TransportUSB, State: model.DeliveryMerged,
		USBPath: target, SKU: cloudRow.SKU,
	}
	if err := a.saveDelivery(usb); err != nil {
		return err
	}
	b.Shelf = target
	b.AliasPaths = nil
	b.CloudPath = ""
	b.CloudState, b.Transport = model.DeliveryMerged, model.TransportUSB
	b.LocalAZW3 = stagedReady(target)
	return nil
}

func skuFromPath(path string) string {
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if i := strings.LastIndexByte(stem, '_'); i > 0 {
		return stem[i+1:]
	}
	return ""
}

// normalizeCloudOnly renames a cloud-only file to the USB name. It runs during
// catalog scans, so the Kindle never shows Title_SKU and Title side by side.
// When a rename/copy fails, it rebuilds the AZW3 from the cached EPUB.
func (a *App) normalizeCloudOnly(ctx context.Context, books []*model.Book) {
	// Kindle filenames are derived from the title, so two catalog books that
	// share one cannot be told apart by filename. Adopting an alias for them
	// could rename the other book's content; leave those for explicit merge.
	titleCount := make(map[string]int, len(books))
	for _, b := range books {
		if b != nil {
			titleCount[strings.ToLower(convert.FatName(b.Title))]++
		}
	}
	for _, b := range books {
		if b == nil || b.Shelf != "" {
			continue
		}
		if titleCount[strings.ToLower(convert.FatName(b.Title))] != 1 {
			b.Status = "云端副本待合并"
			continue
		}
		source := pickCloudAlias(b)
		if source == "" {
			continue
		}
		// Never adopt a title-mate's file: the alias must carry this book's
		// ledger SKU when one is known.
		if b.CloudSKU != "" && !strings.EqualFold(skuFromPath(source), b.CloudSKU) {
			b.Status = "云端副本待合并"
			continue
		}
		target := filepath.Join(filepath.Dir(source), convert.FatName(b.Title)+".azw3")
		targetExists := false
		if info, err := os.Stat(target); err == nil {
			if info.IsDir() {
				b.Status = "云端副本待合并"
				continue
			}
			targetExists = true
			srcHash, srcErr := fileHash(ctx, source)
			dstHash, dstErr := fileHash(ctx, target)
			if srcErr != nil || dstErr != nil || srcHash != dstHash {
				// The plain name already belongs to different bytes (another
				// book, an edited copy, or a purchased file). Never rename over
				// it; leave both copies for an explicit merge.
				b.Status = "云端副本待合并"
				continue
			}
		} else if !os.IsNotExist(err) {
			b.Status = "云端副本待合并"
			continue
		}
		if targetExists {
			// Identical bytes: the plain USB name is already the copy we want.
			if err := mergeSidecar(source, target); err != nil {
				b.Status = "云端副本待合并"
				continue
			}
			_ = os.Remove(source)
			_ = os.RemoveAll(sdrPath(source))
		} else if err := moveOrCopy(source, target); err != nil {
			// Re-check before the fallback rebuild: a concurrent writer may
			// have created the plain name while the move was failing.
			if _, statErr := os.Stat(target); statErr == nil {
				b.Status = "云端副本待合并"
				continue
			}
			if err2 := a.regenerateShelf(ctx, b); err2 != nil {
				b.Status = "云端副本待合并"
				continue
			}
			target = b.Shelf
			// The regenerated copy replaces the cloud download, so carry the
			// cloud reading-position sidecar over before it is removed below.
			if err := mergeSidecar(source, target); err != nil {
				b.Status = "云端副本待合并"
				continue
			}
		} else {
			if err := mergeSidecar(source, target); err != nil {
				b.Status = "云端副本待合并"
				continue
			}
			_ = os.Remove(source)
			_ = os.RemoveAll(sdrPath(source))
		}
		for _, extra := range b.AliasPaths {
			// Only clean duplicates that belong to this cloud copy (the chosen
			// source, its ledger SKU, or its recorded cloud path). AliasPaths
			// also carries 10-char purchased-ASIN files that are warning-only
			// and must never be deleted automatically.
			mine := extra == source ||
				(b.CloudPath != "" && extra == b.CloudPath) ||
				(b.CloudSKU != "" && strings.Contains(strings.ToUpper(filepath.Base(extra)), strings.ToUpper(b.CloudSKU)))
			if !mine {
				continue
			}
			_ = os.Remove(extra)
			_ = os.RemoveAll(sdrPath(extra))
		}
		_ = os.Remove(source)
		_ = os.RemoveAll(sdrPath(source))
		b.Shelf, b.AliasPaths, b.CloudPath = target, nil, source
		b.CloudState, b.Transport = model.DeliveryDownloaded, model.TransportCloud
		b.LocalAZW3 = stagedReady(target)
		d := model.Delivery{
			BookID: b.BookID, Transport: model.TransportCloud, State: model.DeliveryDownloaded,
			SKU: skuFromPath(source), ASIN: skuFromPath(source), USBPath: target,
			CloudPath: source, ContentHash: hashOrEmpty(target),
		}
		// Preserve the upload identity (Target/ContentKey/upload hash) from
		// any account. A fresh row used to wipe ContentKey, and SendCloud's
		// legacy branch then treated the next (changed) build as already
		// delivered and skipped the upload entirely. Reading any account also
		// carries the real target of a file another account delivered, so a
		// target mismatch cannot masquerade as an idempotent same-device send.
		if existing, ok, err := a.deliveryAnyAccount(b.BookID, model.TransportCloud, ""); err == nil && ok {
			d.Target, d.ContentKey = existing.Target, existing.ContentKey
			if existing.ContentHash != "" {
				d.ContentHash = existing.ContentHash
			}
		}
		_ = a.saveDelivery(d)
	}
}

func (a *App) regenerateShelf(ctx context.Context, b *model.Book) error {
	if b.EPUBPath == "" {
		if _, err := a.Download(ctx, b, nil); err != nil {
			return err
		}
	}
	if b.EPUBPath == "" {
		return fmt.Errorf("没有可重建的 EPUB")
	}
	if err := convert.ConvertBook(ctx, b); err != nil {
		return err
	}
	root := a.RootPath()
	if root == "" {
		return fmt.Errorf("未检测到 Kindle")
	}
	if err := convert.CopyBookToShelf(b, root); err != nil {
		return err
	}
	b.LocalAZW3 = true
	return a.MarkUSBDelivered(b)
}

func sdrPath(bookPath string) string {
	return strings.TrimSuffix(bookPath, filepath.Ext(bookPath)) + ".sdr"
}

// mergeSidecar copies cloud sidecar files into the retained book's sidecar.
// Existing files win when they are newer; different hash-named KRDS records
// are all retained, so the Kindle's furthest-position scan still works.
func mergeSidecar(srcBook, dstBook string) error {
	src, dst := sdrPath(srcBook), sdrPath(dstBook)
	if src == dst {
		return nil
	}
	if info, err := os.Stat(src); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	} else if !info.IsDir() {
		return nil
	}
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if info, err := os.Stat(out); err == nil && !info.IsDir() {
			si, err := entry.Info()
			if err != nil {
				return err
			}
			// FAT/exFAT (the Kindle's filesystem) stores mtimes in 2-second
			// buckets. Two sidecars from the same session can compare equal
			// even when the cloud copy holds the newer position, so only a
			// destination clearly older than the source gets to win.
			if info.ModTime().Sub(si.ModTime()) > 2*time.Second {
				return nil
			}
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		// Copy, do not rename: the source sidecar stays for the caller's
		// cleanup, and replaceFile atomically replaces the destination.
		return replaceFile(path, out)
	})
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func moveOrCopy(src, dst string) error {
	// Hard-link first: the destination is created atomically and can never
	// overwrite bytes another writer placed at the same name.
	if err := os.Link(src, dst); err == nil {
		return os.Remove(src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// O_EXCL reserves the plain name. A concurrent writer wins cleanly and we
	// report the conflict instead of silently replacing its content.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	si, err := in.Stat()
	if err != nil {
		_ = os.Remove(dst)
		return err
	}
	di, err := os.Stat(dst)
	if err != nil || di.Size() != si.Size() {
		_ = os.Remove(dst)
		return fmt.Errorf("复制校验失败: %s", dst)
	}
	return os.Remove(src)
}

func replaceFile(src, dst string) error {
	tmpFile, err := os.CreateTemp(filepath.Dir(dst), ".inkbridge-*.merge")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	in, err := os.Open(src)
	if err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmp)
		return err
	}
	_, copyErr := io.Copy(tmpFile, in)
	_ = in.Close()
	if copyErr == nil {
		copyErr = tmpFile.Sync()
	}
	if closeErr := tmpFile.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	// Go's Windows os.Rename uses MoveFileEx(MOVEFILE_REPLACE_EXISTING), so it
	// replaces dst atomically. Never delete dst first: a failed rename would
	// otherwise destroy the file we were asked to keep.
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func fileHash(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	// Stream with cancellation checks so closing the window aborts a large
	// EPUB hash instead of blocking until the whole file is read.
	buf := make([]byte, 128*1024)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			if _, err := h.Write(buf[:n]); err != nil {
				return "", err
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashOrEmpty(path string) string {
	h, _ := fileHash(context.Background(), path)
	return h
}

// CloudTarget returns the persisted target for the GUI.
func (a *App) CloudTarget() string { return a.cloudTarget() }
