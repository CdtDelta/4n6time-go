package eztoolparser

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/parsekit"
	"github.com/cdtdelta/4n6time/internal/timeparse"
)

// Tool type constants for detected EZ Tool CSV formats.
const (
	ToolEvtxECmd                     = "EvtxECmd"
	ToolPECmd                        = "PECmd"
	ToolPECmdTimeline                = "PECmd Timeline"
	ToolLECmd                        = "LECmd"
	ToolJLECmdAutomatic              = "JLECmd Automatic"
	ToolJLECmdCustom                 = "JLECmd Custom"
	ToolAmcacheUnassociatedFiles     = "AmcacheParser UnassociatedFileEntries"
	ToolAmcacheAssociatedFileEntries = "AmcacheParser AssociatedFileEntries"
	ToolAmcacheProgramEntries        = "AmcacheParser ProgramEntries"
	ToolAmcacheDeviceContainers      = "AmcacheParser DeviceContainers"
	ToolAmcacheDevicePnps            = "AmcacheParser DevicePnps"
	ToolAmcacheDriveBinaries         = "AmcacheParser DriveBinaries"
	ToolAmcacheDriverPackages        = "AmcacheParser DriverPackages"
	ToolAmcacheShortCuts             = "AmcacheParser ShortCuts"
	ToolSrumECmdAppTimeline          = "SrumECmd AppTimeline"
	ToolSrumECmdEnergyUsage          = "SrumECmd EnergyUsage"
	ToolSrumECmdNetworkConnections   = "SrumECmd NetworkConnections"
	ToolSrumECmdNetworkUsages        = "SrumECmd NetworkUsages"
	ToolSrumECmdPushNotifications    = "SrumECmd PushNotifications"
	ToolSrumECmdVfuprov              = "SrumECmd vfuprov"
	ToolMFTECmdMFT                   = "MFTECmd $MFT"
	ToolMFTECmdJ                     = "MFTECmd $J"
	ToolMFTECmdBoot                  = "MFTECmd $Boot"
	ToolMFTECmdSDS                   = "MFTECmd $SDS"
	ToolMFTECmdI30                   = "MFTECmd $I30"
	ToolSumECmdClients               = "SumECmd Clients"
	ToolSumECmdClientsDetailed       = "SumECmd ClientsDetailed"
	ToolSumECmdDnsInfo               = "SumECmd DnsInfo"
	ToolSumECmdRoleAccesses          = "SumECmd RoleAccesses"
	ToolSumECmdSystemIdentInfo       = "SumECmd SystemIdentInfo"
	ToolSumECmdRoleInfos             = "SumECmd RoleInfos"
	ToolSumECmdChainedDbInfo         = "SumECmd ChainedDbInfo"
	ToolRecentFileCacheParser        = "RecentFileCacheParser"
	ToolSBECmd                       = "SBECmd"
	ToolRBCmd                        = "RBCmd"
	ToolAppCompatCacheParser         = "AppCompatCacheParser"
	ToolSrumECmdAppResourceUseInfo   = "SrumECmd AppResourceUseInfo"
	ToolWxTCmdActivity               = "WxTCmd Activity"
	ToolWxTCmdPackageIDs             = "WxTCmd PackageIDs"
)

// ReadResult is the shared parser result. Label is the detected tool.
type ReadResult = parsekit.Result

// DetectTool reads the CSV header of a file and returns the detected EZ Tool
// type name. Returns an empty string with a nil error if the file is a valid
// CSV but not a recognized EZ Tool format. Returns a non-nil error only for
// file open or header read failures.
func DetectTool(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := parsekit.NewCSVReader(f)

	header, err := reader.Read()
	if err != nil {
		return "", fmt.Errorf("reading header: %w", err)
	}

	header = trimHeader(header)
	return detectTool(header, path), nil
}

// ValidateFile reads the header of a CSV file and returns nil if it is a
// recognized EZ Tool CSV format. Returns an error otherwise.
func ValidateFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := parsekit.NewCSVReader(f)

	header, err := reader.Read()
	if err != nil {
		return fmt.Errorf("reading header: %w", err)
	}

	header = trimHeader(header)
	tool := detectTool(header, path)
	if tool == "" {
		return fmt.Errorf("not a recognized EZ Tool CSV (columns: %s)", strings.Join(header, ", "))
	}
	return nil
}

// ReadEvents parses a single EZ Tool CSV file and returns expanded timeline events.
// The onProgress callback is called every 10,000 source rows if non-nil.
func ReadEvents(path string, onProgress func(int)) (*ReadResult, error) {
	return parsekit.Collect(func(sink parsekit.Sink) (*parsekit.Result, error) {
		return Stream(path, sink, onProgress)
	})
}

// Stream is ReadEvents with the events handed to sink in batches.
func Stream(path string, sink parsekit.Sink, onProgress func(int)) (*parsekit.Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer f.Close()

	reader := parsekit.NewCSVReader(f)

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("reading header: %w", err)
	}

	header = trimHeader(header)
	tool := detectTool(header, path)
	if tool == "" {
		return nil, fmt.Errorf("not a recognized EZ Tool CSV")
	}

	colIndex := buildColIndex(header)
	tsColumns := timestampColumnsForTool(tool)

	result := parsekit.NewWriter(sink)
	result.Label = tool
	rowNum := 0

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			result.Excluded++
			continue
		}
		rowNum++

		events, bad := expandRow(tool, row, colIndex, header, tsColumns)
		addUnparseable(result, rowNum, bad)
		if len(events) == 0 {
			result.Excluded++
			continue
		}

		if err := result.Add(events...); err != nil {
			return nil, err
		}

		if onProgress != nil && rowNum%10000 == 0 {
			onProgress(result.Count)
		}
	}

	return result.Finish()
}

// trimHeader trims whitespace and carriage returns from header columns.
func trimHeader(header []string) []string {
	for i, col := range header {
		header[i] = strings.TrimSpace(strings.TrimRight(col, "\r"))
	}
	return header
}

// buildColIndex creates a map from column name to index in the row.
func buildColIndex(header []string) map[string]int {
	idx := make(map[string]int, len(header))
	for i, col := range header {
		idx[col] = i
	}
	return idx
}

// colVal returns the trimmed value at the given column name, or empty string if not present.
func colVal(row []string, colIndex map[string]int, col string) string {
	i, ok := colIndex[col]
	if !ok || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(row[i], "\r"))
}

// detectTool identifies the EZ Tool type from CSV header columns: the first
// entry of tools whose detect matches. path is used only when two formats
// share an identical header and the filename is the only reliable
// discriminant (AssociatedFileEntries vs UnassociatedFileEntries).
func detectTool(header []string, path string) string {
	has := make(map[string]bool, len(header))
	for _, col := range header {
		has[col] = true
	}
	for _, t := range tools {
		if t.detect(has, path) {
			return t.name
		}
	}
	return ""
}

// timestampColumnsForTool returns the list of timestamp column names to expand for a tool.
func timestampColumnsForTool(tool string) []string {
	if t := toolByName[tool]; t != nil {
		return t.timestamps
	}
	return nil
}

// macbForTool returns the MACB string for the given tool and timestamp column.
// Most tools use the generic deriveMACB derivation. Tools with format-specific
// conventions (e.g. WxTCmd) override per column in their table entry.
func macbForTool(tool, colName string) string {
	if t := toolByName[tool]; t != nil {
		if macb, ok := t.macb[colName]; ok {
			return macb
		}
	}
	return deriveMACB(colName)
}

// deriveMACB derives the MACB value from a timestamp column name.
func deriveMACB(colName string) string {
	lower := strings.ToLower(colName)

	// Generic timestamp types that contain "created" as a substring but are
	// not file-creation timestamps (e.g., "TimeCreated"). Check before the
	// broader "created" match below.
	if lower == "timecreated" {
		return "...."
	}

	// Created/Birth types
	if strings.Contains(lower, "created") || strings.Contains(lower, "creation") ||
		strings.Contains(lower, "birth") {
		return "...B"
	}

	// Modified/LastRun/LastWrite/Deleted types
	if strings.Contains(lower, "modified") || strings.Contains(lower, "lastrun") ||
		strings.Contains(lower, "previousrun") || strings.Contains(lower, "lastwrite") ||
		strings.Contains(lower, "deleted") {
		return "M..."
	}

	// Accessed types
	if strings.Contains(lower, "accessed") || strings.Contains(lower, "access") ||
		strings.Contains(lower, "interacted") {
		return ".A.."
	}

	// Change types
	if strings.Contains(lower, "change") || strings.Contains(lower, "recordchange") {
		return "..C."
	}

	// Timestamp/Time types (generic)
	if strings.Contains(lower, "timestamp") || strings.Contains(lower, "timecreated") ||
		strings.Contains(lower, "linkdate") || strings.Contains(lower, "exetimestamp") ||
		strings.Contains(lower, "eventtimestamp") || strings.Contains(lower, "endtime") ||
		strings.Contains(lower, "starttime") || strings.Contains(lower, "connectstarttime") {
		return "...."
	}

	return "...."
}

// slashLayouts are the month-first slash forms EZ Tools write (SrumECmd's
// ExeTimestamp, for one), with and without a UTC offset. The general layouts
// have no slash dates because month and day order is a guess elsewhere; here
// the tool is known.
var slashLayouts = []string{
	"01/02/2006 15:04:05 Z07:00",
	"01/02/2006 15:04:05Z07:00",
	"01/02/2006 15:04:05",
}

// normalizeDatetime converts an EZ Tools timestamp to the stored form,
// "YYYY-MM-DD HH:MM:SS" in UTC. A UTC offset is applied, not dropped. The
// kind says whether the value was a time, an empty marker such as
// 0001-01-01, or text that is not a time; the string is empty unless it is
// valid.
func normalizeDatetime(dt string) (string, timeparse.Kind) {
	dt = strings.TrimSpace(dt)
	if len(dt) > 5 && dt[2] == '/' && dt[5] == '/' {
		t, kind := timeparse.ParseIn(dt, slashLayouts...)
		if kind != timeparse.Valid {
			return "", kind
		}
		return timeparse.Format(t), timeparse.Valid
	}
	return timeparse.Normalize(dt)
}

// normalizeForTool is normalizeDatetime, unless the tool's table entry reads
// that column its own way.
func normalizeForTool(tool, col, value string) (string, timeparse.Kind) {
	if t := toolByName[tool]; t != nil {
		if parse := t.parse[col]; parse != nil {
			return parse(value)
		}
	}
	return normalizeDatetime(value)
}

// wmiLayout is the date and time part of a WMI (CIM_DATETIME) value.
const wmiLayout = "20060102150405.000000"

// normalizeWMIDatetime converts a WMI timestamp, yyyymmddHHMMSS.ffffff
// followed by a signed UTC offset in minutes (20230924064606.405328-420), to
// the stored UTC form. The offset is applied: the value is local time.
func normalizeWMIDatetime(dt string) (string, timeparse.Kind) {
	dt = strings.TrimSpace(dt)
	n := len(wmiLayout)
	if len(dt) != n+4 || (dt[n] != '+' && dt[n] != '-') {
		return "", timeparse.Invalid
	}
	t, err := time.Parse(wmiLayout, dt[:n])
	if err != nil {
		return "", timeparse.Invalid
	}
	minutes, err := strconv.Atoi(dt[n+1:])
	if err != nil || minutes > 24*60 {
		return "", timeparse.Invalid
	}
	if dt[n] == '-' {
		minutes = -minutes
	}
	return timeparse.Format(t.Add(-time.Duration(minutes) * time.Minute)), timeparse.Valid
}

// isEmptyTimestamp returns true if the timestamp value should be skipped.
func isEmptyTimestamp(val string) bool {
	val = strings.TrimSpace(strings.TrimRight(val, "\r"))
	if val == "" {
		return true
	}
	if val == "NA" {
		return true
	}
	if strings.HasPrefix(val, "0001-01-01") {
		return true
	}
	// Check for whitespace-only
	if strings.TrimSpace(val) == "" {
		return true
	}
	return false
}

// expandRow generates one Event per non-empty timestamp column for the given row.
func expandRow(tool string, row []string, colIndex map[string]int, header []string, tsColumns []string) (events []*model.Event, bad []badTimestamp) {

	for _, tsCol := range tsColumns {
		rawTS := colVal(row, colIndex, tsCol)
		if isEmptyTimestamp(rawTS) {
			continue
		}
		dt, kind := normalizeForTool(tool, tsCol, rawTS)
		if kind == timeparse.Invalid {
			bad = append(bad, badTimestamp{column: tsCol, value: rawTS})
		}
		if kind != timeparse.Valid {
			continue
		}

		e := mapFieldsForTool(tool, row, colIndex, header, tsCol, tsColumns)
		e.Source = strings.ToUpper(e.Source)
		e.Datetime = dt
		e.Type = tsCol
		e.MACB = macbForTool(tool, tsCol)
		e.Timezone = "UTC"

		events = append(events, e)
	}

	return events, bad
}

// badTimestamp is a timestamp column value that is not empty and not a time.
type badTimestamp struct {
	column string
	value  string
}

// addUnparseable counts the bad timestamp values of one row and keeps the
// first few as examples for the log.
func addUnparseable(w *parsekit.Writer, rowNum int, bad []badTimestamp) {
	w.UnparseableTimestamps += len(bad)
	for _, b := range bad {
		value := strings.Join(strings.Fields(b.value), " ")
		if len(value) > 80 {
			value = value[:80]
		}
		w.AddExample(rowNum, b.column, value)
	}
}

// mapFieldsForTool maps CSV columns to Event struct fields based on the detected tool.
func mapFieldsForTool(tool string, row []string, colIndex map[string]int, header []string, tsCol string, tsColumns []string) *model.Event {
	e := &model.Event{}
	if t := toolByName[tool]; t != nil && t.mapFields != nil {
		t.mapFields(e, row, colIndex)
	}

	// Build extra from tool-specific extra fields + remaining unmapped columns
	extra := buildExtra(tool, row, colIndex, header, tsColumns)
	if extra != "" {
		e.Extra = extra
	}

	return e
}

// firstNonEmpty returns the first non-empty value from the given column names.
func firstNonEmpty(row []string, colIndex map[string]int, cols ...string) string {
	for _, col := range cols {
		v := colVal(row, colIndex, col)
		if v != "" {
			return v
		}
	}
	return ""
}

// joinNonEmpty builds a string by joining non-empty values of the given columns
// with sep. Columns that are empty or missing are skipped.
func joinNonEmpty(row []string, colIndex map[string]int, sep string, cols ...string) string {
	var parts []string
	for _, col := range cols {
		if v := colVal(row, colIndex, col); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, sep)
}

func mapEvtxECmd(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "EVTX"
	e.SourceType = colVal(row, colIndex, "Channel")
	e.Host = colVal(row, colIndex, "Computer")
	e.User = colVal(row, colIndex, "UserName")
	if e.User == "" {
		e.User = colVal(row, colIndex, "UserId")
	}
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.EventID = colVal(row, colIndex, "EventId")
	e.EventType = colVal(row, colIndex, "Level")
	e.Format = "eztool_evtxecmd"

	// Build desc from MapDescription + PayloadData1-6
	var parts []string
	if v := colVal(row, colIndex, "MapDescription"); v != "" {
		parts = append(parts, v)
	}
	for _, col := range []string{"PayloadData1", "PayloadData2", "PayloadData3", "PayloadData4", "PayloadData5", "PayloadData6"} {
		if v := colVal(row, colIndex, col); v != "" {
			parts = append(parts, v)
		}
	}
	e.Desc = strings.Join(parts, " | ")
}

func mapPECmd(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "PF"
	e.SourceType = "Prefetch"
	e.Desc = colVal(row, colIndex, "ExecutableName")
	e.Filename = colVal(row, colIndex, "SourceFilename")
	e.Format = "eztool_pecmd"
}

// mapPECmdTimeline maps PECmd's Timeline file: one row per run, with the
// executable's full path. It has no column for the prefetch file itself.
func mapPECmdTimeline(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "PF"
	e.SourceType = "Prefetch"
	e.Desc = colVal(row, colIndex, "ExecutableName")
	e.Format = "eztool_pecmd"
}

func mapLECmd(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "LNK"
	e.SourceType = "LNK File"
	e.Desc = firstNonEmpty(row, colIndex, "LocalPath", "NetworkPath", "TargetIDAbsolutePath", "RelativePath")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Format = "eztool_lecmd"
}

func mapJLECmdAutomatic(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "JUMPLIST"
	e.SourceType = "Automatic JumpList"
	e.Desc = firstNonEmpty(row, colIndex, "Path", "LocalPath", "TargetIDAbsolutePath")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Format = "eztool_jlecmd"
	e.Notes = colVal(row, colIndex, "AppIdDescription")
}

func mapJLECmdCustom(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "JUMPLIST"
	e.SourceType = "Custom JumpList"
	e.Desc = firstNonEmpty(row, colIndex, "LocalPath", "TargetIDAbsolutePath")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Format = "eztool_jlecmd"
	e.Notes = colVal(row, colIndex, "AppIdDescription")
}

func mapAmcacheUnassociatedFiles(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "AMCACHE"
	e.SourceType = "Amcache Unassociated File Entry"
	e.Desc = firstNonEmpty(row, colIndex, "FullPath", "Name")
	e.Filename = colVal(row, colIndex, "FullPath")
	e.Format = "eztool_amcacheparser"
}

func mapAmcacheDeviceContainers(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Amcache"
	e.SourceType = "Amcache DeviceContainers"
	e.Desc = firstNonEmpty(row, colIndex, "FriendlyName", "KeyName")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "Manufacturer", "ModelName", "ModelNumber")
	e.Format = "eztool_amcacheparser"
}

func mapAmcacheDevicePnps(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Amcache"
	e.SourceType = "Amcache DevicePnps"
	e.Desc = firstNonEmpty(row, colIndex, "Description", "KeyName")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "Class", "Manufacturer", "DriverName", "DriverVerVersion")
	e.Format = "eztool_amcacheparser"
}

func mapAmcacheDriveBinaries(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Amcache"
	e.SourceType = "Amcache DriveBinaries"
	e.Desc = colVal(row, colIndex, "DriverName")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "DriverCompany", "DriverVersion", "Product", "ProductVersion")
	e.Format = "eztool_amcacheparser"
}

func mapAmcacheDriverPackages(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Amcache"
	e.SourceType = "Amcache DriverPackages"
	e.Desc = firstNonEmpty(row, colIndex, "Inf", "KeyName")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "Class", "Provider", "Version", "Directory")
	e.Format = "eztool_amcacheparser"
}

func mapAmcacheShortCuts(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Amcache"
	e.SourceType = "Amcache ShortCuts"
	e.Desc = colVal(row, colIndex, "LnkName")
	e.Notes = colVal(row, colIndex, "KeyName")
	e.Format = "eztool_amcacheparser"
}

func mapSrumBase(e *model.Event, row []string, colIndex map[string]int, sourceType string) {
	e.Source = "SRUM"
	e.SourceType = sourceType
	e.Desc = colVal(row, colIndex, "ExeInfo")
	e.User = colVal(row, colIndex, "UserName")
	if e.User == "" {
		e.User = colVal(row, colIndex, "Sid")
	}
	e.Format = "eztool_srumecmd"
	e.Notes = colVal(row, colIndex, "ExeInfoDescription")
}

func mapAmcacheProgramEntries(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Amcache"
	e.SourceType = "Amcache ProgramEntries"
	e.Desc = firstNonEmpty(row, colIndex, "Name", "ProgramName")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "Publisher", "Version", "Type")
	e.Format = "eztool_amcacheparser"
}

func mapMFTECmdMFT(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "FileSystem"
	e.SourceType = "MFT"
	e.Desc = firstNonEmpty(row, colIndex, "FileName", "Name")
	e.Filename = colVal(row, colIndex, "ParentPath")
	e.Format = "eztool_mftecmd"
}

func mapMFTECmdI30(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "FileSystem"
	e.SourceType = "MFT Index"
	e.Desc = colVal(row, colIndex, "FileName")
	e.Filename = colVal(row, colIndex, "ParentPath")
	if strings.EqualFold(colVal(row, colIndex, "FromSlack"), "true") {
		e.Notes = "Recovered from index slack space"
	}
	e.Format = "eztool_mftecmd"
}

// mapSumECmdClients maps a row of either Clients output: one client (an
// account at an address) using one server role.
func mapSumECmdClients(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "SUM"
	e.SourceType = "SUM Client Access"
	e.User = colVal(row, colIndex, "AuthenticatedUserName")
	e.Host = colVal(row, colIndex, "ClientName")
	e.Desc = joinNonEmpty(row, colIndex, " ", "AuthenticatedUserName", "IpAddress")
	e.Notes = colVal(row, colIndex, "RoleDescription")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Format = "eztool_sumecmd"
}

func mapSumECmdDnsInfo(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "SUM"
	e.SourceType = "SUM DNS"
	e.Host = colVal(row, colIndex, "HostName")
	e.Desc = joinNonEmpty(row, colIndex, " ", "HostName", "Address")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Format = "eztool_sumecmd"
}

func mapSumECmdRoleAccesses(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "SUM"
	e.SourceType = "SUM Role Access"
	e.Desc = colVal(row, colIndex, "RoleDescription")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Format = "eztool_sumecmd"
}

func mapSumECmdSystemIdentInfo(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "SUM"
	e.SourceType = "SUM System Identity"
	e.Host = colVal(row, colIndex, "SystemDnsHostName")
	e.Desc = joinNonEmpty(row, colIndex, " ", "SystemDnsHostName", "SystemDomainName")
	e.Notes = joinNonEmpty(row, colIndex, " ", "SystemManufacturer", "SystemProductName")
	e.Format = "eztool_sumecmd"
}

// mapRecentFileCacheParser maps one program path of RecentFileCache.bcf. The
// cache stores no time per program: the event's time is the cache file's own
// last write, which the note says so it is not read as a run time.
func mapRecentFileCacheParser(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "RecentFileCache"
	e.SourceType = "RecentFileCache Entry"
	e.Desc = colVal(row, colIndex, "Filename")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Notes = "Time is when RecentFileCache.bcf was last written, not when this program ran"
	e.Format = "eztool_recentfilecacheparser"
}

func mapMFTECmdJ(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "FileSystem"
	e.SourceType = "MFT Journal"
	e.Desc = colVal(row, colIndex, "Name")
	e.Filename = colVal(row, colIndex, "ParentPath")
	e.Format = "eztool_mftecmd"
}

func mapSBECmd(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "SHELLBAGS"
	e.SourceType = "Shellbag Entry"
	e.Desc = colVal(row, colIndex, "AbsolutePath")
	e.Format = "eztool_sbecmd"
}

func mapRBCmd(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "FileSystem"
	e.SourceType = "$Recycle.Bin"
	e.Desc = colVal(row, colIndex, "FileName")
	e.Filename = colVal(row, colIndex, "SourceName")
	e.Notes = colVal(row, colIndex, "FileType")
	e.Format = "eztool_rbcmd"
}

func mapAppCompatCacheParser(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "Registry"
	e.SourceType = "AppCompatCache"
	e.Desc = colVal(row, colIndex, "Path")
	e.Filename = colVal(row, colIndex, "SourceFile")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "ControlSet", "CacheEntryPosition")
	e.Format = "eztool_appcompatcacheparser"
}

func mapWxTCmdActivity(e *model.Event, row []string, colIndex map[string]int) {
	e.Source = "WindowsTimeline"
	e.SourceType = "Windows 10 Timeline"
	e.Desc = firstNonEmpty(row, colIndex, "DisplayText", "Executable")
	e.Notes = joinNonEmpty(row, colIndex, "; ", "Executable", "ActivityType", "DevicePlatform")
	e.User = colVal(row, colIndex, "TimeZone")
	e.Format = "eztool_wxtcmd"
}

// extraColumnsForTool returns the tool-specific columns that should be included in extra.
func extraColumnsForTool(tool string) []string {
	if t := toolByName[tool]; t != nil {
		return t.extra
	}
	return nil
}

// mappedColumnsForTool returns the columns that are already mapped to Event fields
// (including timestamp columns), so they are excluded from the "unmapped" extra.
func mappedColumnsForTool(tool string) []string {
	if t := toolByName[tool]; t != nil {
		return t.mapped
	}
	return nil
}

// buildExtra builds the extra field from tool-specific extra columns plus remaining unmapped columns.
func buildExtra(tool string, row []string, colIndex map[string]int, header []string, tsColumns []string) string {
	var extra parsekit.Extra

	// Add tool-specific extra columns (in order, non-empty only)
	for _, col := range extraColumnsForTool(tool) {
		extra.Add(col, colVal(row, colIndex, col))
	}

	// Build set of columns already accounted for
	skip := make(map[string]bool)
	for _, col := range tsColumns {
		skip[col] = true
	}
	for _, col := range extraColumnsForTool(tool) {
		skip[col] = true
	}
	for _, col := range mappedColumnsForTool(tool) {
		skip[col] = true
	}

	// Add remaining unmapped non-empty columns
	for i, val := range row {
		if i >= len(header) {
			break
		}
		col := header[i]
		if skip[col] {
			continue
		}
		extra.Add(col, strings.TrimSpace(strings.TrimRight(val, "\r")))
	}

	return extra.String()
}
