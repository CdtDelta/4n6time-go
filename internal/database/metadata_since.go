package database

import (
	"database/sql"
	"fmt"
	"strings"
)

// editableMetadataFields are the metadata fields an examiner can change on a
// stored event. Their tables are rebuilt in full on every refresh, so a value
// that was edited away drops out; the column is indexed, so that is cheap.
var editableMetadataFields = map[string]bool{"color": true}

// lastEventID returns the highest row id in log2timeline, 0 when it is empty.
func lastEventID(conn *sql.DB, d Dialect) (int64, error) {
	var id int64
	err := conn.QueryRow("SELECT COALESCE(MAX(" + d.IDColumn() + "), 0) FROM log2timeline").Scan(&id)
	return id, err
}

// updateMetadataSince brings the metadata tables up to date after an import
// that added only rows with an id above lastID, by counting those rows alone
// and adding the counts to what the tables hold. UpdateMetadata reads the
// whole table once per field instead, which on a 5,000,000 event case is
// about 7 s after every import, however small.
//
// It relies on two things that hold for log2timeline: events are never
// deleted, and none of the fields counted here can be edited (color can, and
// is rebuilt in full, as the tag list is). ok is false, and nothing is
// changed, when the tables can't be trusted as a starting point: lastID is 0
// or no metadata was ever built. The caller then runs UpdateMetadata.
func updateMetadataSince(conn *sql.DB, d Dialect, lastID int64) (ok bool, err error) {
	if lastID <= 0 {
		return false, nil
	}
	built, err := metadataBuilt(conn)
	if err != nil || !built {
		return false, err
	}

	tx, err := conn.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	const delta = "l2t_metadata_delta"
	for _, f := range metadataFields {
		table, col := metadataTable(f), d.QuoteColumn(f)
		if editableMetadataFields[f] {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return false, fmt.Errorf("clearing %s: %w", table, err)
			}
			if _, err := tx.Exec(fmt.Sprintf(
				"INSERT INTO %s (%s, frequency) SELECT %s, COUNT(%s) FROM log2timeline WHERE %s <> '' GROUP BY %s",
				table, col, col, col, col, col)); err != nil {
				return false, fmt.Errorf("populating %s: %w", table, err)
			}
			continue
		}
		// The new rows are found by their ids. On SQLite the column is named
		// in a form that keeps the planner off the column's own index, which
		// it would otherwise read from end to end to save sorting the groups.
		plain := col
		if s, ok := d.(interface{ UnindexedColumn(string) string }); ok {
			plain = s.UnindexedColumn(col)
		}
		// lastID is a number of ours, written into the statement because a
		// CREATE TABLE AS takes no parameters on PostgreSQL.
		steps := []string{
			fmt.Sprintf("CREATE TEMP TABLE %s AS SELECT %s AS v, COUNT(%s) AS n FROM log2timeline WHERE %s > %d AND %s <> '' GROUP BY %s",
				delta, col, col, d.IDColumn(), lastID, plain, plain),
			fmt.Sprintf("UPDATE %s SET frequency = COALESCE(frequency, 0) + d.n FROM %s d WHERE %s.%s = d.v",
				table, delta, table, col),
			fmt.Sprintf("INSERT INTO %s (%s, frequency) SELECT d.v, d.n FROM %s d WHERE NOT EXISTS (SELECT 1 FROM %s m WHERE m.%s = d.v)",
				table, col, delta, table, col),
			"DROP TABLE " + delta,
		}
		for _, s := range steps {
			if _, err := tx.Exec(s); err != nil {
				return false, fmt.Errorf("adding new %s values: %w", f, err)
			}
		}
	}

	if err := rebuildTagList(tx, d); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// rebuildTagList refills l2t_tags from every event's tag column, as
// UpdateMetadata does: tags can be edited, so only a full read is right.
func rebuildTagList(tx *sql.Tx, d Dialect) error {
	if _, err := tx.Exec("DELETE FROM l2t_tags"); err != nil {
		return fmt.Errorf("clearing l2t_tags: %w", err)
	}
	// Read every row before inserting: PostgreSQL can't run a statement
	// while a result is still open on the same connection.
	rows, err := tx.Query("SELECT DISTINCT tag FROM log2timeline WHERE tag <> ''")
	if err != nil {
		return fmt.Errorf("querying tags: %w", err)
	}
	seen := map[string]bool{}
	var tags []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		for _, t := range strings.Split(raw, ",") {
			if t = strings.TrimSpace(t); t != "" && !seen[t] {
				seen[t] = true
				tags = append(tags, t)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	stmt, err := tx.Prepare("INSERT INTO l2t_tags (tag) VALUES (" + d.Placeholder(1) + ")")
	if err != nil {
		return fmt.Errorf("preparing tag insert: %w", err)
	}
	defer stmt.Close()
	for _, t := range tags {
		if _, err := stmt.Exec(t); err != nil {
			return fmt.Errorf("inserting tag: %w", err)
		}
	}
	return nil
}

// LastEventID returns the highest event row id, 0 for an empty database.
// Read it before an import and pass it to UpdateMetadataSince afterwards.
func (db *SQLiteStore) LastEventID() (int64, error) { return lastEventID(db.conn, db.dialect) }

// UpdateMetadataSince refreshes the metadata tables after an import that
// added the rows above lastID, counting only those rows where it can and
// falling back to UpdateMetadata where it can't (see updateMetadataSince).
func (db *SQLiteStore) UpdateMetadataSince(lastID int64) error {
	if ok, err := updateMetadataSince(db.conn, db.dialect, lastID); err != nil || ok {
		return err
	}
	return db.UpdateMetadata()
}

// LastEventID returns the highest event row id, 0 for an empty database.
func (db *PostgresStore) LastEventID() (int64, error) { return lastEventID(db.conn, db.dialect) }

// UpdateMetadataSince is SQLiteStore.UpdateMetadataSince for PostgreSQL.
// Another examiner importing into the same database at the same moment can
// make a frequency count the same row twice; the values listed stay right.
func (db *PostgresStore) UpdateMetadataSince(lastID int64) error {
	if ok, err := updateMetadataSince(db.conn, db.dialect, lastID); err != nil || ok {
		return err
	}
	return db.UpdateMetadata()
}
