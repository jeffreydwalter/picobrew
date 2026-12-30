package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

const (
	stockZSessionKind = "stock-z-sync-session"
	stockZActiveKind  = "stock-z-sync-active-session"
	stockZLogKind     = "stock-z-sync-session-log"
)

// StockZReport keeps the reported fields separate from the Hub's receipt time.
// The stock logger does not supply an event timestamp or sequence number.
type StockZReport struct {
	ReceivedAt time.Time       `json:"received_at"`
	Body       json.RawMessage `json:"body"`
}

type StockZSession struct {
	UID          string        `json:"uid"`
	EnrollmentID string        `json:"enrollment_id"`
	ID           int32         `json:"id"`
	RecipeID     int32         `json:"recipe_id"`
	Name         string        `json:"name"`
	LibraryID    string        `json:"library_id"`
	Revision     int64         `json:"revision"`
	Create       StockZReport  `json:"create"`
	End          *StockZReport `json:"end,omitempty"`
}

func stockZSessionKey(id int32) string { return strconv.FormatInt(int64(id), 10) }

func writeZRecord(tx *sql.Tx, kind, id string, value any, version int64) error {
	payload, err := json.Marshal(value)
	if err == nil {
		_, err = putRecord(tx, kind, id, payload, version)
	}
	return err
}

func checkStockZEnrollment(reader recordWriter, uid, enrollment string) error {
	var match int
	err := reader.QueryRow(`SELECT 1 FROM records WHERE kind='stock-z-sync' AND id=?
		AND json_extract(CAST(payload AS TEXT),'$.enrollment_id')=?`, uid, enrollment).Scan(&match)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// StockZSessionActive checks the live enrollment and session together. An
// enrollment removed after the caller loaded its machine record is ineligible.
func (s *Store) StockZSessionActive(uid, enrollment string) (bool, error) {
	var active bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM records WHERE kind=? AND id=?)
		FROM records WHERE kind='stock-z-sync' AND id=?
		AND json_extract(CAST(payload AS TEXT),'$.enrollment_id')=?`,
		stockZActiveKind, enrollment, uid, enrollment).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return active, err
}

func matchZReport(left, right json.RawMessage) bool {
	// The OEM serializer emits fields in a fixed order. Marshal both sides so
	// storage escaping (for example an ampersand in a recipe name) and
	// insignificant whitespace cannot turn a retransmission into a conflict.
	a, errA := json.Marshal(left)
	b, errB := json.Marshal(right)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

func (s *Store) StartStockZSession(uid, enrollment string, recipeID int32, name string, body json.RawMessage) (int32, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = checkStockZEnrollment(tx, uid, enrollment); err != nil {
		return 0, err
	}
	var active int32
	_, err = loadLinkRecord(tx, stockZActiveKind, enrollment, &active)
	if err == nil {
		var session StockZSession
		if _, err = loadLinkRecord(tx, stockZSessionKind, stockZSessionKey(active), &session); err != nil {
			return 0, err
		}
		if session.RecipeID != recipeID || session.Name != name || !matchZReport(session.Create.Body, body) {
			return 0, ErrConflict
		}
		return active, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return 0, err
	}

	// Read the current publication inside the write transaction. The owner
	// may have withdrawn or replaced the recipe since the HTTP request began.
	session := StockZSession{UID: uid, EnrollmentID: enrollment, RecipeID: recipeID, Name: name,
		Create: StockZReport{ReceivedAt: time.Now().UTC(), Body: body}}
	if recipeID != -1 || name != "RINSE" {
		err = tx.QueryRow(`SELECT json_extract(item.value,'$.recipe_id'),json_extract(item.value,'$.revision')
		FROM records,json_each(CAST(records.payload AS TEXT),'$.items') AS item
		WHERE records.kind='stock-z-sync' AND records.id=?
		AND json_extract(item.value,'$.id')=? AND json_extract(item.value,'$.name')=?`,
			uid, recipeID, name).Scan(&session.LibraryID, &session.Revision)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		if err != nil {
			return 0, err
		}
	}
	// Wire IDs are positive signed integers and must not alias another module
	// or an old enrollment after the same physical brewer is paired again.
	var lastID int32
	version, err := loadLinkRecord(tx, "stock-z-sync-sequence", "sessions", &lastID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	// The stock end-session endpoint can format at most nine decimal digits.
	if lastID >= 999_999_999 {
		return 0, errors.New("stock Z session IDs exhausted")
	}
	session.ID = lastID + 1
	if err = writeZRecord(tx, "stock-z-sync-sequence", "sessions", session.ID, version); err != nil {
		return 0, err
	}
	if err = writeZRecord(tx, stockZSessionKind, stockZSessionKey(session.ID), session, 0); err != nil {
		return 0, err
	}
	if err = writeZRecord(tx, stockZActiveKind, enrollment, session.ID, 0); err != nil {
		return 0, err
	}
	return session.ID, tx.Commit()
}

// ReportStockZSession applies a log or closing report only to the session that
// owns it. A close may be retried after another brew has already started.
func (s *Store) ReportStockZSession(uid, enrollment string, id int32, recipeID int32, name string, body json.RawMessage, end bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkStockZEnrollment(tx, uid, enrollment); err != nil {
		return err
	}
	key := stockZSessionKey(id)
	var session StockZSession
	version, err := loadLinkRecord(tx, stockZSessionKind, key, &session)
	if err != nil {
		return err
	}
	if session.UID != uid || session.EnrollmentID != enrollment {
		return ErrNotFound
	}
	if end && (session.RecipeID != recipeID || session.Name != name) {
		return ErrConflict
	}
	if session.End != nil {
		if end && matchZReport(session.End.Body, body) {
			return nil
		}
		return ErrConflict
	}
	report := StockZReport{ReceivedAt: time.Now().UTC(), Body: body}
	if end {
		session.End = &report
		if err = writeZRecord(tx, stockZSessionKind, key, session, version); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM records WHERE kind=? AND id=? AND CAST(payload AS TEXT)=?", stockZActiveKind, enrollment, key)
	} else {
		// Limit work per sample regardless of session length. Raw samples have
		// no wire identity; even identical stable readings are observations.
		// The record version is also the sample sequence within this session.
		if err = writeZRecord(tx, stockZLogKind, key+"/"+strconv.FormatInt(version, 10), report, 0); err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE records SET version=version+1 WHERE kind=? AND id=?", stockZSessionKind, key)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
