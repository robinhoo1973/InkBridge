package cache

import (
	"database/sql"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
)

// SaveDelivery upserts one transport row. A book can keep both a USB and a
// cloud row; the active path is chosen by the service, not by deleting the
// historical row.
func (s *Store) SaveDelivery(account string, d model.Delivery) error {
	if s == nil || account == "" || d.BookID == "" || d.Transport == "" {
		return nil
	}
	now := d.UpdatedAt
	if now <= 0 {
		now = time.Now().Unix()
	}
	_, err := s.db.Exec(`INSERT INTO deliveries(
		account,book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account,book_id,transport) DO UPDATE SET
			state=excluded.state, sku=excluded.sku, asin=excluded.asin,
			target=excluded.target, usb_path=excluded.usb_path,
			cloud_path=excluded.cloud_path, content_hash=excluded.content_hash,
			content_key=excluded.content_key,
			error=excluded.error, updated_at=excluded.updated_at`,
		account, d.BookID, string(d.Transport), string(d.State), d.SKU, d.ASIN,
		d.Target, d.USBPath, d.CloudPath, d.ContentHash, d.ContentKey, d.Error, now, now)
	return err
}

// SaveDeliveryIfMissing inserts a row only when the (account,book,transport)
// key is absent. Backfill must never overwrite a tombstone written by delete.
func (s *Store) SaveDeliveryIfMissing(account string, d model.Delivery) error {
	if s == nil || account == "" || d.BookID == "" || d.Transport == "" {
		return nil
	}
	now := d.UpdatedAt
	if now <= 0 {
		now = time.Now().Unix()
	}
	_, err := s.db.Exec(`INSERT INTO deliveries(
		account,book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account,book_id,transport) DO NOTHING`,
		account, d.BookID, string(d.Transport), string(d.State), d.SKU, d.ASIN,
		d.Target, d.USBPath, d.CloudPath, d.ContentHash, d.ContentKey, d.Error, now, now)
	return err
}

// SaveDeliveryHistory records one successfully delivered content version.
// Re-sending identical content updates the same row instead of growing the
// history; changed content keeps the old versions for audit/rollback.
func (s *Store) SaveDeliveryHistory(account string, d model.Delivery) error {
	if s == nil || account == "" || d.BookID == "" || d.Transport == "" || d.ContentKey == "" {
		return nil
	}
	now := d.UpdatedAt
	if now <= 0 {
		now = time.Now().Unix()
	}
	_, err := s.db.Exec(`INSERT INTO delivery_history(
		account,book_id,transport,content_key,sku,state,updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(account,book_id,transport,content_key) DO UPDATE SET
			sku=excluded.sku, state=excluded.state, updated_at=excluded.updated_at`,
		account, d.BookID, string(d.Transport), d.ContentKey, d.SKU, string(d.State), now)
	return err
}

// ListDeliveryHistory returns the content versions recorded for one book's
// transport, newest first.
func (s *Store) ListDeliveryHistory(account, bookID string, transport model.Transport) ([]model.Delivery, error) {
	if s == nil {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT content_key,sku,state,updated_at
		FROM delivery_history WHERE account=? AND book_id=? AND transport=?
		ORDER BY updated_at DESC`, account, bookID, string(transport))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Delivery
	for rows.Next() {
		var (
			d     model.Delivery
			state string
		)
		if err := rows.Scan(&d.ContentKey, &d.SKU, &state, &d.UpdatedAt); err != nil {
			return nil, err
		}
		d.Account, d.BookID, d.Transport, d.State = account, bookID, transport, model.DeliveryState(state)
		out = append(out, d)
	}
	return out, rows.Err()
}

// LoadDelivery returns one transport row.
func (s *Store) LoadDelivery(account, bookID string, transport model.Transport) (model.Delivery, bool, error) {
	if s == nil {
		return model.Delivery{}, false, nil
	}
	row := s.db.QueryRow(`SELECT book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,updated_at
		FROM deliveries WHERE account=? AND book_id=? AND transport=?`, account, bookID, string(transport))
	d, err := scanDelivery(account, row)
	if err == sql.ErrNoRows {
		return model.Delivery{}, false, nil
	}
	if err != nil {
		return model.Delivery{}, false, err
	}
	return d, true, nil
}

// LoadDeliveryAnyAccount finds a delivery row for the physical device,
// ignoring which WeRead account wrote it. This closes the duplicate gap when
// the user logs out/in between USB and cloud delivery. An empty target means
// any target; otherwise rows for that target are preferred by exact match.
func (s *Store) LoadDeliveryAnyAccount(bookID string, transport model.Transport, target string) (model.Delivery, bool, error) {
	if s == nil {
		return model.Delivery{}, false, nil
	}
	query := `SELECT account,book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,updated_at
		FROM deliveries WHERE book_id=? AND transport=?`
	args := []any{bookID, string(transport)}
	if target != "" {
		// Rows written before target tracking have an empty target; treat
		// them as matching any device to stay fail-closed.
		query += ` AND (target=? OR target='')`
		args = append(args, target)
	}
	// Active rows win over tombstones even if another account's Deleted row
	// is newer. Within the active group, an exact-target row wins over a
	// legacy empty-target row, then newest updated_at wins.
	query += ` ORDER BY CASE
		WHEN state IN ('pending','sent','downloaded','merged') THEN 0
		ELSE 1 END, `
	if target != "" {
		query += `CASE WHEN target=? THEN 0 ELSE 1 END, `
		args = append(args, target)
	}
	query += `updated_at DESC LIMIT 1`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return model.Delivery{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return model.Delivery{}, false, rows.Err()
	}
	var (
		d            model.Delivery
		account      string
		transportStr string
		state        string
	)
	if err := rows.Scan(&account, &d.BookID, &transportStr, &state, &d.SKU, &d.ASIN, &d.Target,
		&d.USBPath, &d.CloudPath, &d.ContentHash, &d.ContentKey, &d.Error, &d.UpdatedAt); err != nil {
		return model.Delivery{}, false, err
	}
	d.Account, d.Transport, d.State = account, model.Transport(transportStr), model.DeliveryState(state)
	return d, true, rows.Err()
}

// MarkDeliveryDeletedAnyAccount closes the device-level delivery row for
// every account scope. Deleting a book must not leave a stale active row in
// a previous VID/local scope that blocks future sends.
func (s *Store) MarkDeliveryDeletedAnyAccount(bookID string, transport model.Transport) (int64, error) {
	if s == nil || bookID == "" || transport == "" {
		return 0, nil
	}
	now := time.Now().Unix()
	res, err := s.db.Exec(`UPDATE deliveries SET
		state='deleted', usb_path='', cloud_path='', error='', updated_at=?
		WHERE book_id=? AND transport=?`, now, bookID, string(transport))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}

// ListDeliveries returns every transport row for an account.
func (s *Store) ListDeliveries(account string) ([]model.Delivery, error) {
	if s == nil {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,updated_at
		FROM deliveries WHERE account=? ORDER BY book_id, transport`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Delivery
	for rows.Next() {
		d, err := scanDelivery(account, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MergeDeliveries copies transport rows from the logged-out scope into the
// signed-in account, matching the note-tombstone migration.
func (s *Store) MergeDeliveries(from, to string) error {
	if s == nil || from == "" || to == "" || from == to {
		return nil
	}
	rows, err := s.db.Query(`SELECT book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,updated_at
		FROM deliveries WHERE account=?`, from)
	if err != nil {
		return err
	}
	var all []model.Delivery
	for rows.Next() {
		d, err := scanDelivery(from, rows)
		if err != nil {
			rows.Close()
			return err
		}
		all = append(all, d)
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
	for _, d := range all {
		if _, err := tx.Exec(`INSERT INTO deliveries(
			account,book_id,transport,state,sku,asin,target,usb_path,cloud_path,content_hash,content_key,error,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(account,book_id,transport) DO UPDATE SET
				state=excluded.state, sku=excluded.sku, asin=excluded.asin,
				target=excluded.target, usb_path=excluded.usb_path,
				cloud_path=excluded.cloud_path, content_hash=excluded.content_hash,
				content_key=excluded.content_key,
				error=excluded.error, updated_at=excluded.updated_at
			WHERE excluded.updated_at > deliveries.updated_at`,
			to, d.BookID, string(d.Transport), string(d.State), d.SKU, d.ASIN,
			d.Target, d.USBPath, d.CloudPath, d.ContentHash, d.ContentKey, d.Error, d.UpdatedAt, d.UpdatedAt); err != nil {
			return err
		}
	}
	// History is account scoped too. Move the old versions with the current
	// rows, preserving the newer state on conflict.
	if _, err := tx.Exec(`INSERT INTO delivery_history(
		account,book_id,transport,content_key,sku,state,updated_at)
		SELECT ?, book_id,transport,content_key,sku,state,updated_at
		FROM delivery_history WHERE account=?
		ON CONFLICT(account,book_id,transport,content_key) DO UPDATE SET
			sku=excluded.sku, state=excluded.state, updated_at=excluded.updated_at
		WHERE excluded.updated_at > delivery_history.updated_at`, to, from); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteDelivery removes one transport row. The tombstone state is preferred
// for normal deletes because it keeps the audit trail.
func (s *Store) DeleteDelivery(account, bookID string, transport model.Transport) error {
	if s == nil {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM deliveries WHERE account=? AND book_id=? AND transport=?`,
		account, bookID, string(transport))
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDelivery(account string, row rowScanner) (model.Delivery, error) {
	var (
		d         model.Delivery
		transport string
		state     string
	)
	if err := row.Scan(&d.BookID, &transport, &state, &d.SKU, &d.ASIN, &d.Target,
		&d.USBPath, &d.CloudPath, &d.ContentHash, &d.ContentKey, &d.Error, &d.UpdatedAt); err != nil {
		return model.Delivery{}, err
	}
	d.Account = account
	d.Transport = model.Transport(transport)
	d.State = model.DeliveryState(state)
	return d, nil
}
