package main

import (
	"context"
	"fmt"

	"github.com/cdtdelta/4n6time/internal/database"
	"github.com/cdtdelta/4n6time/internal/model"
)

// pushBatchSize is the number of events a push reads before it hands them to
// the target.
const pushBatchSize = 5000

// pushResult counts what pushEvents did.
type pushResult struct {
	// Inserted is the number of events committed to the target.
	Inserted int
	// Read is the number of evidence events read from the source.
	Read int
	// DroppedNotes counts examiner note rows the read returned. The push
	// read cannot return them; a non-zero count means that guard caught some.
	DroppedNotes int
	// ClearedImports counts events whose import record was missing from
	// idMap. They are pushed without provenance.
	ClearedImports int
}

// pushEvents copies every evidence event from src into dst's log2timeline.
// Events are read and written a batch at a time, in one transaction on dst,
// so a push of any size holds only a batch in memory and a failed push adds
// nothing. onRead and onInserted, if non-nil, receive running counts.
func pushEvents(src, dst database.Store, idMap map[int64]int64, onRead, onInserted func(count int)) (pushResult, error) {
	var res pushResult
	ins, err := database.BeginInsert(dst, onInserted)
	if err != nil {
		return res, fmt.Errorf("starting the insert: %w", err)
	}
	defer ins.Rollback()

	batch := make([]*model.Event, 0, pushBatchSize)
	var insertErr error
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		res.ClearedImports += remapImportIDs(batch, idMap)
		insertErr = ins.Add(batch)
		clear(batch)
		batch = batch[:0]
		return insertErr
	}

	sqlStr, args := buildPushReadQuery()
	err = src.StreamQuery(context.Background(), sqlStr, args, func(e *model.Event) error {
		// Examiner notes must not reach log2timeline: they are copied to
		// examiner_notes separately, and here each would become an editable
		// evidence row.
		if e.ID < 0 {
			res.DroppedNotes++
			return nil
		}
		res.Read++
		batch = append(batch, e)
		if onRead != nil && res.Read%10000 == 0 {
			onRead(res.Read)
		}
		if len(batch) >= pushBatchSize {
			return flush()
		}
		return nil
	})
	if insertErr != nil {
		return res, fmt.Errorf("inserting events: %w", insertErr)
	}
	if err != nil {
		return res, fmt.Errorf("reading events: %w", err)
	}
	if err := flush(); err != nil {
		return res, fmt.Errorf("inserting events: %w", err)
	}
	if res.Read == 0 {
		return res, nil
	}
	res.Inserted, err = ins.Commit()
	if err != nil {
		return res, fmt.Errorf("inserting events: %w", err)
	}
	return res, nil
}
