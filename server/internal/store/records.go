package store

// RecordWrite is one versioned save. Expected follows the rules of Store.Put.
type RecordWrite struct {
	Kind, ID string
	Value    any
	Expected int64
}

// PutAll commits every record or none of them. One stale version rejects the
// whole change.
func (s *Store) PutAll(writes ...RecordWrite) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, write := range writes {
		payload, err := recordPayload(write.Kind, write.ID, write.Value, write.Expected)
		if err != nil {
			return err
		}
		if _, err := putRecord(tx, write.Kind, write.ID, payload, write.Expected); err != nil {
			return err
		}
	}
	return tx.Commit()
}
