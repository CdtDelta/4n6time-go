package app

import "github.com/cdtdelta/4n6time/internal/database"

// metadataSince is implemented by a store that can refresh its filter
// metadata from the rows an import just added instead of the whole table.
type metadataSince interface {
	LastEventID() (int64, error)
	UpdateMetadataSince(lastID int64) error
}

// eventsBeforeImport returns the store's highest event id, for
// refreshMetadata after the import. 0 means "rebuild in full": an empty
// database, a store that can't tell, or a read that failed.
func eventsBeforeImport(store database.Store) int64 {
	if s, ok := store.(metadataSince); ok {
		if id, err := s.LastEventID(); err == nil {
			return id
		}
	}
	return 0
}

// refreshMetadata updates the filter metadata after an import: from the new
// rows alone when the store can and events were there before, otherwise by a
// full rebuild.
func refreshMetadata(store database.Store, before int64) error {
	if s, ok := store.(metadataSince); ok && before > 0 {
		return s.UpdateMetadataSince(before)
	}
	return store.UpdateMetadata()
}
