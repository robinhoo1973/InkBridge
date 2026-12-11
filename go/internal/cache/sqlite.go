// Package cache stores per-account book info, annotations and local note
// tombstones in one SQLite database. JSON files remain the export/rollback
// format; SQLite is the fast, transaction-safe source of truth.
package cache

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

type Store struct {
	db *sql.DB
}

func Open(stateDir string) (*Store, error) {
	// A first run may not have created the state directory yet; SQLite cannot
	// create the database file without it, and cacheDB remembers the failure.
	if stateDir != "" {
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return nil, err
		}
		// Windows mode bits do not express ACLs; the per-user profile ACL is
		// the protection there. On Unix enforce owner-only access.
		if runtime.GOOS != "windows" {
			if err := os.Chmod(stateDir, 0o700); err != nil {
				return nil, fmt.Errorf("收紧状态目录权限: %w", err)
			}
		}
	}
	path := filepath.Join(stateDir, "state.db")
	// The driver splits the DSN at its first '?', so a raw path containing
	// '?' or '#' would be mangled. Use a percent-escaped file: URI instead.
	slashPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	escapedPath := (&url.URL{Path: slashPath}).EscapedPath()
	dsn := "file:" + escapedPath
	if strings.HasPrefix(escapedPath, "/") {
		dsn = "file://" + escapedPath
	}
	dsn += "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			if _, statErr := os.Stat(p); statErr != nil {
				continue
			}
			if err := os.Chmod(p, 0o600); err != nil {
				_ = db.Close()
				return nil, fmt.Errorf("收紧缓存数据库权限: %w", err)
			}
		}
	}
	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	// Schema and column upgrades are one transaction: a failed migration must
	// not leave a database with only half of the new delivery columns.
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS app_state(
  key TEXT PRIMARY KEY,
  json BLOB NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS meta(
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS book_info(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  json BLOB NOT NULL,
  fetched_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id)
);
CREATE TABLE IF NOT EXISTS annotation_sets(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  json_mtime INTEGER NOT NULL DEFAULT 0,
  json_size INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(account, book_id, kind)
);
CREATE TABLE IF NOT EXISTS annotations(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  seq INTEGER NOT NULL,
  key TEXT NOT NULL,
  json BLOB NOT NULL,
  PRIMARY KEY(account, book_id, kind, key)
);
CREATE TABLE IF NOT EXISTS note_tombstones(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  key TEXT NOT NULL,
  text_key TEXT NOT NULL DEFAULT '',
  cloud_action TEXT NOT NULL DEFAULT 'delete',
  remote_id TEXT NOT NULL DEFAULT '',
  cloud_created_at INTEGER NOT NULL DEFAULT 0,
  chapter_uid INTEGER NOT NULL DEFAULT -1,
  deleted_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, key)
);
CREATE INDEX IF NOT EXISTS idx_annotations_book ON annotations(account, book_id, kind, seq);
CREATE TABLE IF NOT EXISTS deliveries(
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
  content_key TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, transport)
);
CREATE INDEX IF NOT EXISTS idx_deliveries_state ON deliveries(account, state, updated_at);
CREATE INDEX IF NOT EXISTS idx_deliveries_lookup ON deliveries(book_id, transport, target, updated_at);
CREATE TABLE IF NOT EXISTS delivery_history(
  account TEXT NOT NULL,
  book_id TEXT NOT NULL,
  transport TEXT NOT NULL,
  content_key TEXT NOT NULL,
  sku TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(account, book_id, transport, content_key)
);
CREATE INDEX IF NOT EXISTS idx_delivery_history_book ON delivery_history(book_id, transport, updated_at);
`)
	if err != nil {
		return err
	}
	// Old databases predate these columns. PRAGMA checks make the ALTERs
	// idempotent without swallowing real errors from a corrupt schema.
	for _, col := range []struct {
		table, name, ddl string
	}{
		{"deliveries", "content_key", `ALTER TABLE deliveries ADD COLUMN content_key TEXT NOT NULL DEFAULT ''`},
		{"annotation_sets", "json_mtime", `ALTER TABLE annotation_sets ADD COLUMN json_mtime INTEGER NOT NULL DEFAULT 0`},
		{"annotation_sets", "json_size", `ALTER TABLE annotation_sets ADD COLUMN json_size INTEGER NOT NULL DEFAULT 0`},
		{"note_tombstones", "text_key", `ALTER TABLE note_tombstones ADD COLUMN text_key TEXT NOT NULL DEFAULT ''`},
		{"note_tombstones", "cloud_action", `ALTER TABLE note_tombstones ADD COLUMN cloud_action TEXT NOT NULL DEFAULT 'delete'`},
		{"note_tombstones", "remote_id", `ALTER TABLE note_tombstones ADD COLUMN remote_id TEXT NOT NULL DEFAULT ''`},
		{"note_tombstones", "cloud_created_at", `ALTER TABLE note_tombstones ADD COLUMN cloud_created_at INTEGER NOT NULL DEFAULT 0`},
		{"note_tombstones", "chapter_uid", `ALTER TABLE note_tombstones ADD COLUMN chapter_uid INTEGER NOT NULL DEFAULT -1`},
	} {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+col.table+`') WHERE name=?`, col.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	// The index references the column added above, so it must be created
	// after the legacy ALTER, not in the initial schema block.
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_deliveries_content_key ON deliveries(content_key)`); err != nil {
		return err
	}
	return tx.Commit()
}

// SetAnnotationStamp records the legacy JSON file identity that accompanied
// the SQLite write, so an external JSON edit can be detected even on
// filesystems with coarse mtimes.
func (s *Store) SetAnnotationStamp(account, bookID, kind string, mtime, size int64) error {
	if s == nil {
		return nil
	}
	_, err := s.db.Exec(`UPDATE annotation_sets SET json_mtime=?, json_size=? WHERE account=? AND book_id=? AND kind=?`,
		mtime, size, account, bookID, kind)
	return err
}

// AnnotationJSONChanged reports whether the JSON file differs from the one
// written with the SQLite row.
func (s *Store) AnnotationJSONChanged(account, bookID, kind string, mtime, size int64) bool {
	if s == nil {
		return false
	}
	var sm, ss int64
	if err := s.db.QueryRow(`SELECT json_mtime,json_size FROM annotation_sets WHERE account=? AND book_id=? AND kind=?`, account, bookID, kind).Scan(&sm, &ss); err != nil {
		return true
	}
	return sm != mtime || ss != size
}

func (s *Store) LoadAnnotations(account, bookID, kind string) ([]model.Annotation, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	var updated int64
	err := s.db.QueryRow(`SELECT updated_at FROM annotation_sets WHERE account=? AND book_id=? AND kind=?`, account, bookID, kind).Scan(&updated)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	rows, err := s.db.Query(`SELECT json FROM annotations WHERE account=? AND book_id=? AND kind=? ORDER BY seq`, account, bookID, kind)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []model.Annotation
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, false, err
		}
		var a model.Annotation
		if err := json.Unmarshal(data, &a); err != nil {
			return nil, false, err
		}
		out = append(out, a)
	}
	return out, true, rows.Err()
}

// AnnotationSetUpdated returns when the SQLite copy of a note set was last
// written, letting the service import a newer legacy JSON file.
func (s *Store) AnnotationSetUpdated(account, bookID, kind string) (int64, bool) {
	if s == nil {
		return 0, false
	}
	var updated int64
	err := s.db.QueryRow(`SELECT updated_at FROM annotation_sets WHERE account=? AND book_id=? AND kind=?`, account, bookID, kind).Scan(&updated)
	if err != nil {
		return 0, false
	}
	return updated, true
}

func (s *Store) SaveAnnotations(account, bookID, kind string, anns []model.Annotation) error {
	if s == nil {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixNano()
	if _, err := tx.Exec(`INSERT INTO annotation_sets(account,book_id,kind,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(account,book_id,kind) DO UPDATE SET updated_at=excluded.updated_at`, account, bookID, kind, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM annotations WHERE account=? AND book_id=? AND kind=?`, account, bookID, kind); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO annotations(account,book_id,kind,seq,key,json) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, a := range anns {
		data, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if _, err := stmt.Exec(account, bookID, kind, i, a.Key, data); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LoadBookInfo(account, bookID string) ([]byte, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	var data []byte
	err := s.db.QueryRow(`SELECT json FROM book_info WHERE account=? AND book_id=?`, account, bookID).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s *Store) SaveBookInfo(account, bookID string, data []byte, fetchedAt int64) error {
	if s == nil {
		return nil
	}
	if fetchedAt <= 0 {
		fetchedAt = time.Now().Unix()
	}
	_, err := s.db.Exec(`INSERT INTO book_info(account,book_id,json,fetched_at) VALUES(?,?,?,?)
		ON CONFLICT(account,book_id) DO UPDATE SET json=excluded.json, fetched_at=excluded.fetched_at`,
		account, bookID, data, fetchedAt)
	return err
}

func (s *Store) Tombstones(account, bookID string) (map[string]bool, error) {
	return s.stringSet(`SELECT key FROM note_tombstones WHERE account=? AND book_id=?`, account, bookID)
}

func (s *Store) AddTombstones(account, bookID string, keys []string) error {
	return s.AddTombstoneEntries(account, bookID, keys, nil, "delete")
}

// TombstoneRecord is one persisted local deletion. Action is "delete" when
// the cloud copy should be removed, or "local" for a local-only deletion.
type TombstoneRecord struct {
	Key            string
	TextKey        string
	Action         string
	RemoteID       string
	CloudCreatedAt int64
	ChapterUID     int
}

// TombstoneRecords returns all deletion records for a book, including the
// synthetic text:<identity> keys used by Kindle clipping uploads.
func (s *Store) TombstoneRecords(account, bookID string) ([]TombstoneRecord, error) {
	if s == nil {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT key,text_key,cloud_action,remote_id,cloud_created_at,chapter_uid FROM note_tombstones WHERE account=? AND book_id=?`, account, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TombstoneRecord
	for rows.Next() {
		var rec TombstoneRecord
		if err := rows.Scan(&rec.Key, &rec.TextKey, &rec.Action, &rec.RemoteID, &rec.CloudCreatedAt, &rec.ChapterUID); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func putTombstone(tx *sql.Tx, account, bookID, key, textKey, action, remoteID string, cloudCreatedAt int64, chapterUID int, at int64) error {
	if key == "" {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO note_tombstones(account,book_id,key,text_key,cloud_action,remote_id,cloud_created_at,chapter_uid,deleted_at) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account,book_id,key) DO UPDATE SET
			text_key=CASE WHEN excluded.text_key='' THEN note_tombstones.text_key ELSE excluded.text_key END,
			cloud_action=excluded.cloud_action,
			remote_id=CASE WHEN excluded.remote_id='' THEN note_tombstones.remote_id ELSE excluded.remote_id END,
			cloud_created_at=CASE WHEN excluded.cloud_created_at=0 THEN note_tombstones.cloud_created_at ELSE excluded.cloud_created_at END,
			chapter_uid=CASE WHEN excluded.chapter_uid<0 THEN note_tombstones.chapter_uid ELSE excluded.chapter_uid END,
			deleted_at=MAX(note_tombstones.deleted_at,excluded.deleted_at)`,
		account, bookID, key, textKey, action, remoteID, cloudCreatedAt, chapterUID, at)
	return err
}

// AddTombstoneEntry records one deletion with the cloud object identity, so a
// later pull can distinguish the deleted object from a re-created note at the
// same chapter+range key.
func (s *Store) AddTombstoneEntry(account, bookID, key, textKey, action, remoteID string, cloudCreatedAt int64, chapterUID int) error {
	if s == nil || key == "" {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := putTombstone(tx, account, bookID, key, textKey, action, remoteID, cloudCreatedAt, chapterUID, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// AddTombstoneEntries records annotation keys and the normalized text identity
// used by Kindle clipping records, which use a different key scheme. action
// is "delete" to remove the cloud copy or "local" to keep it.
func (s *Store) AddTombstoneEntries(account, bookID string, keys []string, textKeys []string, action string) error {
	if s == nil || (len(keys) == 0 && len(textKeys) == 0) {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	put := func(key, textKey string) error {
		return putTombstone(tx, account, bookID, key, textKey, action, "", 0, -1, now)
	}
	for i, key := range keys {
		tk := ""
		if i < len(textKeys) {
			tk = textKeys[i]
		}
		if err := put(key, tk); err != nil {
			return err
		}
	}
	for i := len(keys); i < len(textKeys); i++ {
		if textKeys[i] != "" {
			if err := put("text:"+textKeys[i], textKeys[i]); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// RemoveTombstones clears several local deletions in one transaction.
func (s *Store) RemoveTombstones(account, bookID string, keys []string) error {
	if s == nil || len(keys) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, key := range keys {
		if _, err := tx.Exec(`DELETE FROM note_tombstones WHERE account=? AND book_id=? AND key=?`, account, bookID, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TombstoneTexts returns normalized text identities of locally deleted notes.
func (s *Store) TombstoneTexts(account, bookID string) (map[string]bool, error) {
	return s.stringSet(`SELECT text_key FROM note_tombstones WHERE account=? AND book_id=? AND text_key<>''`, account, bookID)
}

func (s *Store) stringSet(query string, args ...any) (map[string]bool, error) {
	out := map[string]bool{}
	if s == nil {
		return out, nil
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return out, err
		}
		out[key] = true
	}
	return out, rows.Err()
}

func (s *Store) LoadAppState(key string) ([]byte, bool, error) {
	if s == nil {
		return nil, false, nil
	}
	var data []byte
	err := s.db.QueryRow(`SELECT json FROM app_state WHERE key=?`, key).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s *Store) AppStateUpdated(key string) (int64, bool) {
	if s == nil {
		return 0, false
	}
	var updated int64
	if err := s.db.QueryRow(`SELECT updated_at FROM app_state WHERE key=?`, key).Scan(&updated); err != nil {
		return 0, false
	}
	return updated, true
}

func (s *Store) SaveAppState(key string, data []byte) error {
	if s == nil {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO app_state(key,json,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET json=excluded.json, updated_at=excluded.updated_at`,
		key, data, time.Now().UnixNano())
	return err
}

func (s *Store) Meta(key string) (string, bool) {
	if s == nil {
		return "", false
	}
	var value string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&value); err != nil {
		return "", false
	}
	return value, true
}

func (s *Store) SetMeta(key, value string) error {
	if s == nil {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// MergeTombstones copies deletions from one account scope to another. Used
// when a user deletes notes while logged out (local scope) and then logs in.
func (s *Store) MergeTombstones(from, to string) error {
	if s == nil || from == "" || to == "" || from == to {
		return nil
	}
	rows, err := s.db.Query(`SELECT book_id,key,text_key,cloud_action,remote_id,cloud_created_at,chapter_uid,deleted_at FROM note_tombstones WHERE account=?`, from)
	if err != nil {
		return err
	}
	type row struct {
		book, key, text, action, remoteID string
		createdAt, at                     int64
		chapterUID                        int
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.book, &r.key, &r.text, &r.action, &r.remoteID, &r.createdAt, &r.chapterUID, &r.at); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range all {
		if err := putTombstone(tx, to, r.book, r.key, r.text, r.action, r.remoteID, r.createdAt, r.chapterUID, r.at); err != nil {
			return err
		}
	}
	return tx.Commit()
}
