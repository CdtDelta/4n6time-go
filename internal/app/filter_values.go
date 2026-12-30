package app

import (
	"errors"
	"fmt"
	"sort"
)

// filterPanelFields are the filter panel's dropdown fields, in panel order.
var filterPanelFields = []string{"source", "sourcetype", "type", "user", "host", importIDField}

// GetFilterValues returns every filter panel dropdown's values in one call:
// field name to its values. baseField, baseOp, and baseValue are the active
// tab's base query; an empty baseField means the unscoped main view.
//
// Unscoped values come from the metadata tables (Store.GetFilterValues), so no
// call scans log2timeline unless the metadata was never built. Scoped values
// run the existing per-field query (GetFilteredDistinctValues) unchanged, one
// field after another, inside this single call.
//
// A field that fails is logged and left out, as the panel did when it made one
// call per field. The call fails only when no field could be loaded.
func (a *App) GetFilterValues(baseField, baseOp, baseValue string) (map[string][]string, error) {
	defer a.useStore()()
	if a.store == nil {
		return nil, fmt.Errorf("no database open")
	}

	var result map[string][]string
	var err error
	if baseField == "" {
		result, err = a.store.GetFilterValues(filterPanelFields)
	} else {
		result, err = a.scopedFilterValues(baseField, baseOp, baseValue)
	}
	if err != nil {
		a.logError("Loading filter values: " + err.Error())
		if len(result) == 0 {
			return nil, fmt.Errorf("loading filter values: %w", err)
		}
	}
	return result, nil
}

// scopedFilterValues returns each panel field's values among the tab's rows,
// sorted: in one read where the store can, otherwise by
// GetFilteredDistinctValues for each field, with per-field errors joined.
func (a *App) scopedFilterValues(baseField, baseOp, baseValue string) (map[string][]string, error) {
	result := make(map[string][]string, len(filterPanelFields))
	sorted := func(counts map[string]int64) []string {
		values := make([]string, 0, len(counts))
		for v := range counts {
			values = append(values, v)
		}
		sort.Strings(values)
		return values
	}

	// A store that can count every field in one read of the tab's rows does
	// so. The fields get the same values as from a query each: a row with no
	// import_id is skipped for that field as "import_id IS NOT NULL" skips it.
	if one, ok := a.store.(scopedValueCounter); ok {
		where, args, err := a.tabBaseWhere(baseField, baseOp, baseValue)
		if err != nil {
			return nil, err
		}
		for _, f := range filterPanelFields {
			if !isValidModelField(f) {
				return nil, fmt.Errorf("invalid field: %s", f)
			}
		}
		counts, err := one.DistinctValuesScoped(filterPanelFields, where, args)
		if err != nil {
			return nil, err
		}
		for _, f := range filterPanelFields {
			result[f] = sorted(counts[f])
		}
		return result, nil
	}

	var errs []error
	for _, f := range filterPanelFields {
		counts, err := a.filteredDistinctValues(f, baseField, baseOp, baseValue)
		if err != nil {
			errs = append(errs, fmt.Errorf("loading %s values: %w", f, err))
			continue
		}
		result[f] = sorted(counts)
	}
	return result, errors.Join(errs...)
}

// scopedValueCounter is implemented by a store that counts several fields'
// values in one read of the matching rows (SQLiteStore.DistinctValuesScoped).
type scopedValueCounter interface {
	DistinctValuesScoped(fields []string, whereClause string, whereArgs []interface{}) (map[string]map[string]int64, error)
}
