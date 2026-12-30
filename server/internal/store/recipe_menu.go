package store

import (
	"database/sql"
	"errors"
)

// PutReviewedRecipeMenu atomically verifies the reviewed library and brewer
// record versions before publishing the compiled menu to polling hardware.
func (s *Store) PutReviewedRecipeMenu(kind, id string, value any, expected int64, recipeVersions map[string]int64) (int64, error) {
	payload, err := recordPayload(kind, id, value, expected)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for recipeID, want := range recipeVersions {
		var version int64
		err := tx.QueryRow("SELECT version FROM records WHERE kind = 'recipe' AND id = ?", recipeID).Scan(&version)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && version != want) {
			return 0, ErrConflict
		}
		if err != nil {
			return 0, err
		}
	}
	version, err := putRecord(tx, kind, id, payload, expected)
	if err != nil {
		return 0, err
	}
	return version, tx.Commit()
}

// DeleteStockZRegistration removes one enrollment and the status/factory
// approval it owned, so re-enrolling the same UID starts with a clean state.
func (s *Store) DeleteStockZRegistration(uid, enrollmentID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`DELETE FROM records WHERE kind='stock-z-sync' AND id=?
		AND json_extract(CAST(payload AS TEXT), '$.enrollment_id')=?`, uid, enrollmentID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	if _, err = tx.Exec(`DELETE FROM records WHERE (kind='stock-z-sync-last-check-in' AND id=?) OR (kind='stock-z-sync-oem-update' AND id=?)`, enrollmentID, uid); err != nil {
		return err
	}
	return tx.Commit()
}
