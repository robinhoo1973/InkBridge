package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/annotations"
	"github.com/robinhoo1973/InkBridge/go/internal/cache"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
)

// cacheDB opens the shared SQLite cache lazily. A failure is non-fatal: the
// JSON caches remain the rollback path and keep the app working.
func (a *App) cacheDB() *cache.Store {
	a.mu.Lock()
	if a.cacheClosed {
		a.mu.Unlock()
		return nil
	}
	if store := a.cacheStore; store != nil {
		a.mu.Unlock()
		return store
	}
	if a.cacheErr != nil && time.Since(a.cacheRetryAt) < 30*time.Second {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	a.cacheOpenMu.Lock()
	defer a.cacheOpenMu.Unlock()
	a.mu.Lock()
	if a.cacheClosed {
		a.mu.Unlock()
		return nil
	}
	if store := a.cacheStore; store != nil {
		a.mu.Unlock()
		return store
	}
	a.mu.Unlock()
	s, err := cache.Open(a.Paths.StateDir)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cacheClosed {
		if s != nil {
			_ = s.Close()
		}
		return nil
	}
	a.cacheStore, a.cacheErr = s, err
	if err != nil {
		a.cacheRetryAt = time.Now()
	} else {
		a.cacheRetryAt = time.Time{}
	}
	return a.cacheStore
}

// CacheHealth reports why SQLite caches are unavailable, if they are. Callers
// should treat note counts as unknown while this is non-nil.
func (a *App) CacheHealth() error {
	_ = a.cacheDB()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cacheErr
}

func (a *App) accountVID() string {
	if s := a.session(); s != nil {
		if vid := s.SelfVID(); vid != "" {
			return vid
		}
	}
	return "local"
}

const (
	noteKindMine   = "mine"
	noteKindPublic = "public"
)

// loadNotesCache prefers SQLite, then migrates the legacy JSON file on first
// read. The full slice keeps its original order via the seq column.
func (a *App) loadNotesCache(bookID, kind string) ([]model.Annotation, error) {
	account := a.accountVID()
	store := a.cacheDB()
	if account == "local" {
		// Logged out: SQLite has no authoritative account row. Read the JSON
		// mirror so an offline rebuild does not silently drop all notes.
		store = nil
	}
	// The legacy JSON cache has no account field. Import it only for the
	// account that claimed it first; a different VID must start empty rather
	// than inherit another account's notes.
	marker := "json-migrated:" + bookID + ":" + kind
	if store != nil {
		anns, ok, err := store.LoadAnnotations(account, bookID, kind)
		if err != nil {
			// SQLite is authoritative. Falling through to the JSON import on a
			// read error replaced the account's rows with a missing/stale
			// mirror; fail closed instead of destroying notes.
			return nil, fmt.Errorf("读取笔记缓存失败: %w", err)
		}
		if ok {
			if !legacyJSONNewer(a.Paths.StateDir, bookID, kind, store, account) {
				return anns, nil
			}
			// The JSON mirror was rewritten. If another account owns it, this
			// account's SQLite rows are still authoritative; only the JSON
			// import must be suppressed, never the account's own data.
			if owner, marked := store.Meta(marker); marked && owner != account {
				return anns, nil
			}
		}
	}
	if store != nil {
		if owner, ok := store.Meta(marker); ok && owner != account {
			return []model.Annotation{}, nil
		}
	}
	var (
		anns []model.Annotation
		err  error
	)
	if kind == noteKindPublic {
		anns, err = annotations.LoadPublic(a.Paths.StateDir, bookID)
	} else {
		anns, err = annotations.Load(a.Paths.StateDir, bookID)
	}
	if err != nil {
		return nil, err
	}
	if store != nil {
		// Only stamp/mark the JSON once the row is actually stored; otherwise
		// the stale SQLite row would be treated as current and the newer JSON
		// ignored on every later load.
		if err := store.SaveAnnotations(account, bookID, kind, anns); err == nil {
			a.stampNotesJSON(store, account, bookID, kind)
			_ = store.SetMeta(marker, account)
		}
	}
	return anns, nil
}

// stampNotesJSON records the legacy file identity for the row just written.
func (a *App) stampNotesJSON(store *cache.Store, account, bookID, kind string) {
	path := annotations.Path(a.Paths.StateDir, bookID)
	if kind == noteKindPublic {
		path = annotations.PublicPath(a.Paths.StateDir, bookID)
	}
	if info, err := os.Stat(path); err == nil {
		_ = store.SetAnnotationStamp(account, bookID, kind, info.ModTime().UnixNano(), info.Size())
	}
}

// preferSQLiteState picks the newer of SQLite and JSON per document. Save
// order is JSON then SQLite, so a crash between the two leaves JSON newer and
// it wins on the next launch; otherwise SQLite (the authoritative copy) wins.
func (a *App) preferSQLiteState() {
	store := a.cacheDB()
	if store == nil {
		return
	}
	load := func(key, path string, target *map[string]any) {
		var jsonMap map[string]any
		jsonValid := false
		if data, err := os.ReadFile(path); err == nil {
			if json.Unmarshal(data, &jsonMap) == nil && jsonMap != nil {
				jsonValid = true
			}
		}
		info, statErr := os.Stat(path)
		updated, hasDB := store.AppStateUpdated(key)
		jsonNewer := jsonValid && statErr == nil && (!hasDB || info.ModTime().UnixNano() > updated)
		if jsonNewer {
			*target = jsonMap
			if data, err := json.Marshal(jsonMap); err == nil {
				_ = store.SaveAppState(key, data)
			}
			return
		}
		if hasDB {
			if data, ok, err := store.LoadAppState(key); err == nil && ok {
				var m map[string]any
				if json.Unmarshal(data, &m) == nil && m != nil {
					*target = m
					return
				}
			}
		}
		// Only a parsed JSON document may seed SQLite. A corrupt or unreadable
		// file must never replace a good DB copy with the caller's default.
		if jsonValid {
			*target = jsonMap
			if data, err := json.Marshal(jsonMap); err == nil {
				_ = store.SaveAppState(key, data)
			}
		}
	}
	load("state", a.Paths.StateFile, &a.State)
	load("ledger", a.Paths.Ledger, &a.Ledger)
}

func (a *App) mirrorStateCache() {
	store := a.cacheDB()
	if store == nil {
		return
	}
	if data, err := json.Marshal(a.State); err == nil {
		_ = store.SaveAppState("state", data)
	}
	if data, err := json.Marshal(a.Ledger); err == nil {
		_ = store.SaveAppState("ledger", data)
	}
}

// saveNotesCache writes SQLite as the source of truth and the JSON file as a
// rollback/export copy. JSON is written first so its mtime is older than the
// SQLite row and a later load does not mistake it for an external edit.
func (a *App) saveNotesCache(bookID, kind string, anns []model.Annotation) error {
	account := a.accountVID()
	store := a.cacheDB()
	if account == "local" {
		store = nil
	}
	var jsonErr error
	if kind == noteKindPublic {
		jsonErr = annotations.SavePublic(a.Paths.StateDir, bookID, anns)
	} else {
		jsonErr = annotations.Save(a.Paths.StateDir, bookID, anns)
	}
	if store != nil {
		if err := store.SaveAnnotations(account, bookID, kind, anns); err != nil {
			// SQLite is authoritative; a failure here is never success even if
			// the JSON mirror happened to be written.
			if jsonErr != nil {
				return errors.Join(fmt.Errorf("保存笔记到 SQLite 失败: %w", err), jsonErr)
			}
			return fmt.Errorf("保存笔记到 SQLite 失败: %w", err)
		}
		a.stampNotesJSON(store, account, bookID, kind)
		_ = store.SetMeta("json-migrated:"+bookID+":"+kind, account)
		if jsonErr != nil {
			// SQLite is authoritative and already has the notes. A read-only
			// or full state dir must not make a successful cache write look
			// like a failed pull; surface the degraded rollback mirror as a
			// warning instead.
			fmt.Fprintf(os.Stderr, "警告: 写入笔记 JSON 镜像失败: %v\n", jsonErr)
		}
		return nil
	}
	return jsonErr
}

// legacyJSONNewer reports whether an external writer touched the JSON cache
// after SQLite was last updated. The stored file identity (mtime + size)
// avoids second-granularity mistakes on the Pi's filesystem.
func legacyJSONNewer(stateDir, bookID, kind string, store *cache.Store, account string) bool {
	path := annotations.Path(stateDir, bookID)
	if kind == noteKindPublic {
		path = annotations.PublicPath(stateDir, bookID)
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return store.AnnotationJSONChanged(account, bookID, kind, info.ModTime().UnixNano(), info.Size())
}

func (a *App) tombstoneStore() (*cache.Store, error) {
	store := a.cacheDB()
	if store == nil {
		// Fail closed: an empty set would let PullNotes re-import notes the
		// user deleted earlier. The callers treat a non-nil error as
		// "do not rebuild yet".
		return nil, fmt.Errorf("%w：本地删除记录不可用", errLedgerUnavailable)
	}
	return store, nil
}

func (a *App) noteTombstones(bookID string) (map[string]bool, error) {
	store, err := a.tombstoneStore()
	if err != nil {
		return nil, err
	}
	return store.Tombstones(a.accountVID(), bookID)
}

// MergeLocalAccount moves logged-out tombstones into the signed-in VID scope.
func (a *App) MergeLocalAccount() {
	store := a.cacheDB()
	if store == nil {
		return
	}
	if vid := a.accountVID(); vid != "local" {
		_ = store.MergeTombstones("local", vid)
		_ = store.MergeDeliveries("local", vid)
	}
}

func (a *App) addNoteTombstones(bookID string, keys []string) error {
	store := a.cacheDB()
	if store == nil {
		return nil
	}
	return store.AddTombstones(a.accountVID(), bookID, keys)
}

// noteIdentity is the cross-source identity used by Kindle clipping records.
// WeRead annotation keys and clipping keys are unrelated, but both carry the
// same highlight/thought text; matching on that prevents a locally deleted
// note from being re-uploaded from My Clippings.
func noteIdentity(text, note string) string {
	return normalizeIdentityText(text) + "\x00" + normalizeIdentityText(note)
}

func normalizeIdentityText(s string) string {
	return util.RemoveSpace(s)
}

func (a *App) noteTombstoneTexts(bookID string) (map[string]bool, error) {
	store, err := a.tombstoneStore()
	if err != nil {
		return nil, err
	}
	return store.TombstoneTexts(a.accountVID(), bookID)
}

func (a *App) noteTombstoneRecords(bookID string) ([]cache.TombstoneRecord, error) {
	store, err := a.tombstoneStore()
	if err != nil {
		return nil, err
	}
	return store.TombstoneRecords(a.accountVID(), bookID)
}

// TombstoneNotes records local deletions. Later pulls filter these keys even
// when WeRead still returns them, so a rebuild cannot resurrect them.
func (a *App) TombstoneNotes(bookID string, keys []string) error {
	return a.addNoteTombstones(bookID, keys)
}

// DeleteLocalNote removes one note from the local mine cache and records a
// tombstone. syncCloud controls whether the next pull also deletes the WeRead
// copy; false keeps the cloud note untouched.
func (a *App) DeleteLocalNote(bookID, key string, syncCloud bool) error {
	if key == "" {
		return fmt.Errorf("笔记 key 为空")
	}
	store := a.cacheDB()
	if store == nil {
		// Without a durable tombstone the next pull would resurrect the note.
		// Refuse the deletion instead of silently losing it.
		return fmt.Errorf("本地删除记录不可用（缓存数据库无法打开），已取消删除")
	}
	anns, err := a.loadNotesCache(bookID, noteKindMine)
	if err != nil {
		return err
	}
	out := anns[:0]
	var deleted *model.Annotation
	for i := range anns {
		if anns[i].Key == key {
			cp := anns[i]
			deleted = &cp
			continue
		}
		out = append(out, anns[i])
	}
	// Persist the tombstone first. If the process dies before the cache write,
	// the deletion still wins on the next pull; the reverse order silently
	// revoked the deletion.
	identity, remoteID, createdAt, chapterUID := "", "", int64(0), -1
	if deleted != nil {
		identity = noteIdentity(deleted.Text, deleted.Note)
		remoteID = deleted.RemoteID
		createdAt = deleted.CreatedAt
		chapterUID = deleted.ChapterUID
	}
	action := "local"
	if syncCloud {
		action = "delete"
	}
	if err := store.AddTombstoneEntry(a.accountVID(), bookID, key, identity, action, remoteID, createdAt, chapterUID); err != nil {
		return err
	}
	if err := a.saveNotesCache(bookID, noteKindMine, out); err != nil {
		return err
	}
	return nil
}

// cloudPresentKeys returns ledger keys that synced to WeRead before. A local
// clipping for such a key that is absent from the current cloud snapshot was
// deleted in WeRead; uploading it again would resurrect it.
func (a *App) cloudPresentKeys(bookID string) map[string]bool {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	out := map[string]bool{}
	ann, _ := a.Ledger["annotations"].(map[string]any)
	for key, raw := range ann {
		m, _ := raw.(map[string]any)
		if m == nil || fmt.Sprint(m["book_id"]) != bookID {
			continue
		}
		if present, _ := m["cloud_present"].(bool); present {
			out[key] = true
			// Older ledgers key rows as "<bookID>:<stableKey>"; Go writes
			// the plain stable key. Accept both so a deleted note written by
			// either implementation is not uploaded again.
			prefix := bookID + ":"
			if strings.HasPrefix(key, prefix) {
				out[strings.TrimPrefix(key, prefix)] = true
			} else {
				out[prefix+key] = true
			}
		}
	}
	return out
}

// tombstoneSets splits local deletions into "hide locally" and "delete in
// WeRead" sets. A local-only deletion still hides the note and blocks a
// re-upload, but must never remove the cloud copy.
func tombstoneSets(records []cache.TombstoneRecord) (dead, deadText, cloudDead, cloudDeadText map[string]bool) {
	dead = map[string]bool{}
	deadText = map[string]bool{}
	cloudDead = map[string]bool{}
	cloudDeadText = map[string]bool{}
	for _, rec := range records {
		dead[rec.Key] = true
		if rec.TextKey != "" {
			deadText[rec.TextKey] = true
		}
		if rec.Action == "delete" {
			cloudDead[rec.Key] = true
			if rec.TextKey != "" {
				cloudDeadText[rec.TextKey] = true
			}
		}
	}
	return
}

// filterTombstoned removes notes the user deleted locally. Local deletion wins
// over the cloud copy, so the synced EPUB does not resurrect them.
func filterTombstoned(anns []model.Annotation, dead map[string]bool) []model.Annotation {
	if len(dead) == 0 {
		return anns
	}
	out := anns[:0]
	for _, a := range anns {
		if dead[a.Key] {
			continue
		}
		out = append(out, a)
	}
	return out
}

// filterTombstonedText drops cloud annotations whose highlight/thought text
// matches a locally deleted item. WeRead keys can differ from the key recorded
// when the local deletion happened, especially for Kindle clippings.
func filterTombstonedText(anns []model.Annotation, dead map[string]bool) []model.Annotation {
	if len(dead) == 0 {
		return anns
	}
	out := anns[:0]
	for _, a := range anns {
		if dead[noteIdentity(a.Text, a.Note)] {
			continue
		}
		out = append(out, a)
	}
	return out
}

// saveBookInfoCache mirrors the detail cache into SQLite while retaining the
// JSON file for rollback.
func (a *App) saveBookInfoCache(bookID string, info any, fetchedAt int64) error {
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	store := a.cacheDB()
	if store == nil {
		return nil
	}
	return store.SaveBookInfo(a.accountVID(), bookID, data, fetchedAt)
}

func (a *App) loadBookInfoCache(bookID string) ([]byte, bool, error) {
	store := a.cacheDB()
	if store == nil {
		return nil, false, nil
	}
	return store.LoadBookInfo(a.accountVID(), bookID)
}
