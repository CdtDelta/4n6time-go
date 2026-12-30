package eztoolparser

import (
	"path/filepath"
	"strings"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/timeparse"
)

// toolDef is everything the parser knows about one EZ Tools CSV format.
// Adding a format is one entry in tools (and its Tool constant): how to
// recognize the header, which columns are timestamps, and how a row becomes
// an event.
type toolDef struct {
	// name is the tool name reported to the user and matched by callers.
	name string

	// detect reports whether a header (as a set of column names) is this
	// format. path is for the rare case where two formats share a header and
	// only the filename tells them apart. Entries are tried in table order
	// and the first match wins, so a format whose columns are a superset of
	// another's must come first.
	detect func(has map[string]bool, path string) bool

	// timestamps are the columns that each produce one event per row when
	// they hold a time. A recognized format with none produces no events
	// (see NoTimestampFormats).
	timestamps []string

	// macb overrides deriveMACB for the named timestamp columns.
	macb map[string]string

	// parse reads the named timestamp columns in a layout only this tool
	// writes, instead of normalizeDatetime.
	parse map[string]func(string) (string, timeparse.Kind)

	// mapFields sets the event fields that come from the row: source,
	// sourcetype, desc, filename, format, and so on. The caller sets
	// datetime, type, MACB, timezone and extra.
	mapFields func(e *model.Event, row []string, colIndex map[string]int)

	// extra are the columns written first in the extra field, in this order.
	extra []string

	// mapped are the columns mapFields already used. They are left out of
	// the extra field's remaining columns, along with timestamps and extra.
	mapped []string
}

// tools is every recognized format, in detection order.
var tools = []*toolDef{
	{
		name: ToolEvtxECmd,
		detect: func(has map[string]bool, _ string) bool {
			return has["RecordNumber"] && has["EventRecordId"] && has["TimeCreated"] && has["Channel"]
		},
		timestamps: []string{"TimeCreated"},
		mapFields:  mapEvtxECmd,
		mapped: []string{"Channel", "Computer", "UserName", "UserId", "SourceFile",
			"EventId", "Level", "MapDescription", "PayloadData1", "PayloadData2",
			"PayloadData3", "PayloadData4", "PayloadData5", "PayloadData6"},
	},
	{
		name: ToolPECmd,
		detect: func(has map[string]bool, _ string) bool {
			return has["ExecutableName"] && has["Hash"] && has["RunCount"] && has["LastRun"]
		},
		timestamps: []string{"LastRun", "PreviousRun0", "PreviousRun1", "PreviousRun2", "PreviousRun3",
			"PreviousRun4", "PreviousRun5", "PreviousRun6",
			"SourceCreated", "SourceModified", "SourceAccessed",
			"Volume0Created", "Volume1Created"},
		mapFields: mapPECmd,
		extra: []string{"Hash", "RunCount", "Size", "Version", "Volume0Name", "Volume0Serial",
			"Directories", "FilesLoaded"},
		mapped: []string{"ExecutableName", "SourceFilename"},
	},
	// PECmd's second file, *_Timeline.csv: every run time of the main
	// output as one row each. Its two columns are the whole header.
	{
		name: ToolPECmdTimeline,
		detect: func(has map[string]bool, _ string) bool {
			return len(has) == 2 && has["RunTime"] && has["ExecutableName"]
		},
		timestamps: []string{"RunTime"},
		// The same notation the main output's LastRun gets.
		macb:      map[string]string{"RunTime": deriveMACB("LastRun")},
		mapFields: mapPECmdTimeline,
		mapped:    []string{"ExecutableName"},
	},
	// JLECmd comes before LECmd: its CSVs also hold the LECmd signature
	// columns.
	{
		name: ToolJLECmdAutomatic,
		detect: func(has map[string]bool, _ string) bool {
			return has["AppId"] && has["AppIdDescription"] &&
				has["DestListVersion"] && has["EntryNumber"] && has["InteractionCount"]
		},
		timestamps: []string{"CreationTime", "LastModified", "TargetCreated", "TargetModified",
			"TargetAccessed", "SourceCreated", "SourceModified", "SourceAccessed", "TrackerCreatedOn"},
		mapFields: mapJLECmdAutomatic,
		extra: []string{"AppId", "EntryNumber", "InteractionCount", "PinStatus",
			"Hostname", "MacAddress", "MachineID", "MachineMACAddress", "Arguments"},
		mapped: []string{"Path", "LocalPath", "TargetIDAbsolutePath", "SourceFile", "AppIdDescription"},
	},
	{
		name: ToolJLECmdCustom,
		detect: func(has map[string]bool, _ string) bool {
			return has["AppId"] && has["AppIdDescription"] &&
				has["EntryName"] && has["TargetCreated"] && !has["DestListVersion"]
		},
		timestamps: []string{"TargetCreated", "TargetModified", "TargetAccessed",
			"SourceCreated", "SourceModified", "SourceAccessed", "TrackerCreatedOn"},
		mapFields: mapJLECmdCustom,
		extra:     []string{"AppId", "EntryName", "MachineID", "MachineMACAddress", "Arguments"},
		mapped:    []string{"LocalPath", "TargetIDAbsolutePath", "SourceFile", "AppIdDescription"},
	},
	{
		name: ToolLECmd,
		detect: func(has map[string]bool, _ string) bool {
			return has["SourceFile"] && has["TargetCreated"] && has["TargetModified"] && has["LocalPath"] && has["DriveType"]
		},
		timestamps: []string{"TargetCreated", "TargetModified", "TargetAccessed",
			"SourceCreated", "SourceModified", "SourceAccessed", "TrackerCreatedOn"},
		mapFields: mapLECmd,
		extra: []string{"FileSize", "DriveType", "VolumeSerialNumber", "VolumeLabel",
			"MachineID", "MachineMACAddress", "MACVendor", "Arguments", "WorkingDirectory"},
		mapped: []string{"LocalPath", "NetworkPath", "TargetIDAbsolutePath", "RelativePath", "SourceFile"},
	},
	{
		name: ToolAmcacheProgramEntries,
		detect: func(has map[string]bool, _ string) bool {
			return has["InstallDateArpLastModified"]
		},
		timestamps: []string{"KeyLastWriteTimestamp", "InstallDate", "InstallDateArpLastModified",
			"InstallDateMsi", "InstallDateFromLinkFile"},
		mapFields: mapAmcacheProgramEntries,
		extra:     []string{"ProgramId", "Language", "Source", "RootDirPath", "UninstallString"},
		mapped:    []string{"Name", "ProgramName", "Publisher", "Version", "Type"},
	},
	// AssociatedFileEntries and UnassociatedFileEntries share one header, so
	// the filename decides, and Unassociated is the default.
	{
		name: ToolAmcacheAssociatedFileEntries,
		detect: func(has map[string]bool, path string) bool {
			if !amcacheFileEntries(has) {
				return false
			}
			lower := strings.ToLower(filepath.Base(path))
			return !strings.Contains(lower, "unassociated") && strings.Contains(lower, "associatedfile")
		},
		timestamps: []string{"FileKeyLastWriteTimestamp", "LinkDate"},
		mapFields:  mapAmcacheUnassociatedFiles,
		extra:      amcacheFileEntriesExtra,
		mapped:     []string{"FullPath", "Name"},
	},
	{
		name:       ToolAmcacheUnassociatedFiles,
		detect:     func(has map[string]bool, _ string) bool { return amcacheFileEntries(has) },
		timestamps: []string{"FileKeyLastWriteTimestamp", "LinkDate"},
		mapFields:  mapAmcacheUnassociatedFiles,
		extra:      amcacheFileEntriesExtra,
		mapped:     []string{"FullPath", "Name"},
	},
	{
		name: ToolAmcacheShortCuts,
		detect: func(has map[string]bool, _ string) bool {
			return amcacheKeyed(has) && has["LnkName"]
		},
		timestamps: []string{"KeyLastWriteTimestamp"},
		mapFields:  mapAmcacheShortCuts,
		mapped:     []string{"KeyName", "LnkName"},
	},
	{
		name: ToolAmcacheDriveBinaries,
		detect: func(has map[string]bool, _ string) bool {
			return amcacheKeyed(has) && has["DriverTimeStamp"]
		},
		timestamps: []string{"KeyLastWriteTimestamp", "DriverTimeStamp", "DriverLastWriteTime"},
		mapFields:  mapAmcacheDriveBinaries,
		extra: []string{"DriverInBox", "DriverIsKernelMode", "DriverSigned", "DriverCheckSum",
			"DriverId", "DriverPackageStrongName", "DriverType", "ImageSize", "Inf", "Service",
			"WdfVersion"},
		mapped: []string{"DriverName", "DriverCompany", "DriverVersion", "Product", "ProductVersion"},
	},
	{
		name: ToolAmcacheDevicePnps,
		detect: func(has map[string]bool, _ string) bool {
			return amcacheKeyed(has) && has["BusReportedDescription"]
		},
		// DriverVerDate is a date with no time (06-21-2006), so it is not a
		// timestamp column: an event at a made-up midnight would mislead. It
		// is kept in the extra field.
		timestamps: []string{"KeyLastWriteTimestamp"},
		mapFields:  mapAmcacheDevicePnps,
		extra: []string{"ClassGuid", "Compid", "ContainerId", "DriverId", "DriverPackageStrongName",
			"Enumerator", "HWID", "Inf", "InstallState", "MatchingId", "Model", "Provider",
			"Service", "Stackid", "ProblemCode", "DriverVerDate"},
		mapped: []string{"KeyName", "Description", "Class", "Manufacturer", "DriverName", "DriverVerVersion"},
	},
	{
		name: ToolAmcacheDriverPackages,
		detect: func(has map[string]bool, _ string) bool {
			return amcacheKeyed(has) && has["Hwids"]
		},
		timestamps: []string{"KeyLastWriteTimestamp", "Date"},
		mapFields:  mapAmcacheDriverPackages,
		extra:      []string{"DriverInBox", "Hwids", "SubmissionId", "SYSFILE"},
		mapped:     []string{"KeyName", "Inf", "Class", "Provider", "Version", "Directory"},
	},
	{
		name: ToolAmcacheDeviceContainers,
		detect: func(has map[string]bool, _ string) bool {
			return amcacheKeyed(has) && has["DiscoveryMethod"]
		},
		timestamps: []string{"KeyLastWriteTimestamp"},
		mapFields:  mapAmcacheDeviceContainers,
		extra: []string{"Categories", "PrimaryCategory", "State", "IsActive", "IsConnected",
			"IsPaired", "IsNetworked", "IsMachineContainer"},
		mapped: []string{"KeyName", "FriendlyName", "Manufacturer", "ModelName", "ModelNumber"},
	},
	// SrumECmd: every table shares the base columns.
	{
		name: ToolSrumECmdAppTimeline,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["DurationMs"] && has["EndTime"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp", "EndTime"},
		mapFields:  mapSrum("SRUM App Timeline"),
		extra:      []string{"DurationMs"},
		mapped:     srumMapped,
	},
	{
		name: ToolSrumECmdEnergyUsage,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["ChargeLevel"] && has["DesignedCapacity"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp", "EventTimestamp"},
		mapFields:  mapSrum("SRUM Energy Usage"),
		extra:      []string{"ChargeLevel", "DesignedCapacity", "FullChargedCapacity"},
		mapped:     srumMapped,
	},
	{
		name: ToolSrumECmdNetworkConnections,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["ConnectedTime"] && has["ConnectStartTime"] && has["InterfaceLuid"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp", "ConnectStartTime"},
		mapFields:  mapSrum("SRUM Network Connection"),
		extra:      []string{"ConnectedTime", "InterfaceType", "ProfileName"},
		mapped:     srumMapped,
	},
	{
		name: ToolSrumECmdNetworkUsages,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["BytesReceived"] && has["BytesSent"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp"},
		mapFields:  mapSrum("SRUM Network Usage"),
		extra:      []string{"BytesReceived", "BytesSent", "InterfaceType", "ProfileName"},
		mapped:     srumMapped,
	},
	{
		name: ToolSrumECmdPushNotifications,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["NotificationType"] && has["PayloadSize"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp"},
		mapFields:  mapSrum("SRUM Push Notification"),
		extra:      []string{"NetworkType", "NotificationType", "PayloadSize"},
		mapped:     srumMapped,
	},
	{
		name: ToolSrumECmdAppResourceUseInfo,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["BackgroundBytesRead"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp"},
		mapFields:  mapSrum("SRUM App Resource Use"),
		extra: []string{"BackgroundBytesRead", "BackgroundBytesWritten", "ForegroundBytesRead",
			"ForegroundBytesWritten", "FaceTime"},
		mapped: srumMapped,
	},
	{
		name: ToolSrumECmdVfuprov,
		detect: func(has map[string]bool, _ string) bool {
			return srumBase(has) && has["Flags"] && has["Duration"] && has["StartTime"] && !has["ChargeLevel"]
		},
		timestamps: []string{"Timestamp", "ExeTimestamp", "StartTime", "EndTime"},
		mapFields:  mapSrum("SRUM VFU Provider"),
		extra:      []string{"Flags", "Duration"},
		mapped:     srumMapped,
	},
	// MFTECmd $Boot (volume boot record) and $SDS (security descriptor
	// stream) have no timestamp columns.
	{
		name: ToolMFTECmdBoot,
		detect: func(has map[string]bool, _ string) bool {
			return has["EntryPoint"] && has["Signature"] && has["BytesPerSector"] && has["SectorsPerCluster"]
		},
	},
	{
		name: ToolMFTECmdSDS,
		detect: func(has map[string]bool, _ string) bool {
			return has["Hash"] && has["OwnerSid"] && has["GroupSid"] && has["SaclAceCount"]
		},
	},
	// MFTECmd $I30 (directory index entries, slack included). Its timestamps
	// are those of the $FILE_NAME copy kept in the index.
	{
		name: ToolMFTECmdI30,
		detect: func(has map[string]bool, _ string) bool {
			return has["FromSlack"] && has["SelfMftEntry"] && has["ParentMftEntry"] && has["RecordModifiedOn"]
		},
		timestamps: []string{"CreatedOn", "ContentModifiedOn", "RecordModifiedOn", "LastAccessedOn"},
		macb: map[string]string{
			"CreatedOn":         "...B",
			"ContentModifiedOn": "M...",
			"RecordModifiedOn":  "..C.",
			"LastAccessedOn":    ".A..",
		},
		mapFields: mapMFTECmdI30,
		extra: []string{"SelfMftEntry", "SelfMftSequence", "ParentMftEntry", "ParentMftSequence",
			"Flags", "NameType", "FromSlack", "Offset", "LogicalSize", "PhysicalSize", "SourceFile"},
		mapped: []string{"FileName", "ParentPath"},
	},
	// SumECmd (User Access Logging). ClientsDetailed is Clients with one row
	// per day of activity, so it comes first: its columns are a superset.
	// Date has no time and stays in the extra field, as DriverVerDate does.
	{
		name: ToolSumECmdClientsDetailed,
		detect: func(has map[string]bool, _ string) bool {
			return sumClients(has) && has["DayNumber"]
		},
		timestamps: sumClientsTimestamps,
		macb:       sumClientsMACB,
		mapFields:  mapSumECmdClients,
		extra:      []string{"Date", "Count", "DayNumber", "IpAddress", "TotalAccesses", "RoleGuid", "TenantId"},
		mapped:     sumClientsMapped,
	},
	{
		name: ToolSumECmdClients,
		detect: func(has map[string]bool, _ string) bool {
			return sumClients(has) && !has["DayNumber"]
		},
		timestamps: sumClientsTimestamps,
		macb:       sumClientsMACB,
		mapFields:  mapSumECmdClients,
		extra:      []string{"IpAddress", "TotalAccesses", "RoleGuid", "TenantId"},
		mapped:     sumClientsMapped,
	},
	{
		name: ToolSumECmdDnsInfo,
		detect: func(has map[string]bool, _ string) bool {
			return has["HostName"] && has["Address"] && has["LastSeen"] && has["SourceDirectory"]
		},
		timestamps: []string{"LastSeen"},
		mapFields:  mapSumECmdDnsInfo,
		extra:      []string{"Address"},
		mapped:     []string{"HostName", "SourceFile"},
	},
	{
		name: ToolSumECmdRoleAccesses,
		detect: func(has map[string]bool, _ string) bool {
			return has["RoleGuid"] && has["RoleDescription"] && has["FirstSeen"] && has["LastSeen"]
		},
		timestamps: []string{"FirstSeen", "LastSeen"},
		mapFields:  mapSumECmdRoleAccesses,
		extra:      []string{"RoleGuid"},
		mapped:     []string{"RoleDescription", "SourceFile"},
	},
	// OsLastBootUpTime is a WMI timestamp, local time with an offset in
	// minutes; no other EZ Tools column is written that way.
	{
		name: ToolSumECmdSystemIdentInfo,
		detect: func(has map[string]bool, _ string) bool {
			return has["CreationTime"] && has["OsLastBootUpTime"] && has["SystemDnsHostName"] && has["OsBuild"]
		},
		timestamps: []string{"CreationTime", "OsLastBootUpTime"},
		macb:       map[string]string{"CreationTime": "....", "OsLastBootUpTime": "...."},
		parse:      map[string]func(string) (string, timeparse.Kind){"OsLastBootUpTime": normalizeWMIDatetime},
		mapFields:  mapSumECmdSystemIdentInfo,
		extra: []string{"OsMajor", "OsMinor", "OsBuild", "OsSerialNumber", "SystemSerialNumber",
			"SystemSmbiosUuid", "OsCurrentTimeZone"},
		mapped: []string{"SystemDnsHostName", "SystemDomainName", "SystemManufacturer", "SystemProductName"},
	},
	// SumECmd RoleInfos (role names) and ChainedDbInfo (which database holds
	// which year) are lookup tables with no timestamp columns. Their short
	// headers are matched whole.
	{
		name: ToolSumECmdRoleInfos,
		detect: func(has map[string]bool, _ string) bool {
			return len(has) == 4 && has["RoleGuid"] && has["RoleName"] && has["ProductName"] && has["SourceDirectory"]
		},
	},
	{
		name: ToolSumECmdChainedDbInfo,
		detect: func(has map[string]bool, _ string) bool {
			return len(has) == 3 && has["Year"] && has["FileName"] && has["SourceDirectory"]
		},
	},
	// RecentFileCacheParser (RecentFileCache.bcf, Windows 7). The cache holds
	// program paths and no time for any of them; the only times in the file
	// are the cache file's own, the same on every row. Each program is one
	// event at the cache's last write, the latest moment it can have been
	// added. The created time and the accessed time (in practice when the
	// tool ran) stay in the extra field. The five columns are the whole header.
	{
		name: ToolRecentFileCacheParser,
		detect: func(has map[string]bool, _ string) bool {
			return len(has) == 5 && has["SourceFile"] && has["SourceCreated"] && has["SourceModified"] &&
				has["SourceAccessed"] && has["Filename"]
		},
		timestamps: []string{"SourceModified"},
		mapFields:  mapRecentFileCacheParser,
		extra:      []string{"SourceCreated", "SourceAccessed"},
		mapped:     []string{"Filename", "SourceFile"},
	},
	// MFTECmd $J (USN journal): UpdateTimestamp is the unique discriminant.
	{
		name: ToolMFTECmdJ,
		detect: func(has map[string]bool, _ string) bool {
			return has["UpdateTimestamp"] && has["UpdateReasons"]
		},
		timestamps: []string{"UpdateTimestamp"},
		mapFields:  mapMFTECmdJ,
		extra: []string{"UpdateReasons", "EntryNumber", "SequenceNumber",
			"ParentEntryNumber", "ParentSequenceNumber"},
		mapped: []string{"Name", "ParentPath"},
	},
	{
		name: ToolMFTECmdMFT,
		detect: func(has map[string]bool, _ string) bool {
			return has["EntryNumber"] && has["SequenceNumber"] && has["ParentEntryNumber"] && !has["UpdateTimestamp"]
		},
		timestamps: []string{"Created0x10", "LastModified0x10", "LastRecordChange0x10", "LastAccess0x10",
			"Created0x30", "LastModified0x30", "LastRecordChange0x30", "LastAccess0x30"},
		mapFields: mapMFTECmdMFT,
		extra: []string{"SequenceNumber", "InUse", "FileSize", "Extension", "IsDirectory",
			"HasAds", "IsAds", "Copied", "SiFlags", "NameType", "ReferenceCount",
			"SecurityId", "UpdateSequenceNumber", "ZoneIdContents"},
		mapped: []string{"FileName", "Name", "ParentPath"},
	},
	{
		name: ToolSBECmd,
		detect: func(has map[string]bool, _ string) bool {
			return has["BagPath"] && has["AbsolutePath"] && has["ShellType"] && has["FirstInteracted"]
		},
		timestamps: []string{"CreatedOn", "ModifiedOn", "AccessedOn", "LastWriteTime",
			"FirstInteracted", "LastInteracted"},
		mapFields: mapSBECmd,
		extra: []string{"BagPath", "ShellType", "Value", "Slot", "NodeSlot", "MRUPosition",
			"MFTEntry", "MFTSequenceNumber", "HasExplored", "Miscellaneous"},
		mapped: []string{"AbsolutePath"},
	},
	// RBCmd ($Recycle.Bin)
	{
		name: ToolRBCmd,
		detect: func(has map[string]bool, _ string) bool {
			return has["SourceName"] && has["FileType"] && has["FileName"] && has["FileSize"] && has["DeletedOn"]
		},
		timestamps: []string{"DeletedOn"},
		mapFields:  mapRBCmd,
		extra:      []string{"FileSize"},
		mapped:     []string{"SourceName", "FileName", "FileType"},
	},
	// AppCompatCacheParser (ShimCache)
	{
		name: ToolAppCompatCacheParser,
		detect: func(has map[string]bool, _ string) bool {
			return has["ControlSet"] && has["CacheEntryPosition"] && has["Path"] && has["LastModifiedTimeUTC"] && has["Executed"] && has["Duplicate"]
		},
		timestamps: []string{"LastModifiedTimeUTC"},
		mapFields:  mapAppCompatCacheParser,
		extra:      []string{"Executed", "Duplicate"},
		mapped:     []string{"Path", "SourceFile", "ControlSet", "CacheEntryPosition"},
	},
	// WxTCmd Activity (Windows 10 Timeline)
	{
		name: ToolWxTCmdActivity,
		detect: func(has map[string]bool, _ string) bool {
			return has["ActivityTypeOrg"] && has["ActivityType"] && has["Executable"] && has["StartTime"] && has["ETag"]
		},
		timestamps: []string{"StartTime", "EndTime", "LastModifiedTime",
			"LastModifiedOnClient", "OriginalLastModifiedOnClient"},
		macb: map[string]string{
			"StartTime":                    "M...",
			"EndTime":                      "M...",
			"LastModifiedTime":             ".AB.",
			"LastModifiedOnClient":         ".AB.",
			"OriginalLastModifiedOnClient": ".AB.",
		},
		mapFields: mapWxTCmdActivity,
		extra:     []string{"Duration", "IsLocalOnly", "CreatedInCloud", "ETag"},
		mapped:    []string{"DisplayText", "Executable", "ActivityType", "DevicePlatform", "TimeZone"},
	},
	// WxTCmd PackageIDs is a lookup table with no forensic timestamps.
	{
		name: ToolWxTCmdPackageIDs,
		detect: func(has map[string]bool, _ string) bool {
			return has["Platform"] && has["AdditionalInformation"] && has["Expires"] && !has["PackageIdHash"]
		},
	},
}

// toolByName indexes tools by name.
var toolByName = func() map[string]*toolDef {
	m := make(map[string]*toolDef, len(tools))
	for _, t := range tools {
		m[t.name] = t
	}
	return m
}()

// NoTimestampFormats contains tool names for recognized formats that have no
// timestamp columns and therefore produce no timeline events. Files matching
// these formats are skipped with an explanatory message rather than treated
// as unknown.
var NoTimestampFormats = func() map[string]struct{} {
	m := map[string]struct{}{}
	for _, t := range tools {
		if len(t.timestamps) == 0 {
			m[t.name] = struct{}{}
		}
	}
	return m
}()

// amcacheFileEntries is the header shared by the Amcache Associated and
// Unassociated file entry outputs.
func amcacheFileEntries(has map[string]bool) bool {
	return has["ApplicationName"] && has["ProgramId"] && has["SHA1"] && has["FileKeyLastWriteTimestamp"]
}

var amcacheFileEntriesExtra = []string{"SHA1", "ApplicationName", "ProgramId", "Size", "Version",
	"ProductVersion", "ProductName", "BinaryType", "Language", "Description", "FileExtension"}

// amcacheKeyed is the base of the Amcache outputs keyed by registry key.
func amcacheKeyed(has map[string]bool) bool {
	return has["KeyName"] && has["KeyLastWriteTimestamp"]
}

// sumClients is the columns both SumECmd Clients outputs have.
func sumClients(has map[string]bool) bool {
	return has["RoleGuid"] && has["AuthenticatedUserName"] && has["InsertDate"] && has["LastAccess"] && has["IpAddress"]
}

var (
	sumClientsTimestamps = []string{"InsertDate", "LastAccess"}
	// InsertDate is the client's first access in that database's year.
	sumClientsMACB   = map[string]string{"InsertDate": "....", "LastAccess": ".A.."}
	sumClientsMapped = []string{"AuthenticatedUserName", "ClientName", "RoleDescription", "SourceFile"}
)

// srumBase is the columns every SrumECmd table has.
func srumBase(has map[string]bool) bool {
	return has["Id"] && has["Timestamp"] && has["ExeInfo"] && has["SidType"]
}

var srumMapped = []string{"ExeInfo", "UserName", "Sid", "ExeInfoDescription"}

// mapSrum is mapSrumBase for one SRUM table's sourcetype.
func mapSrum(sourceType string) func(*model.Event, []string, map[string]int) {
	return func(e *model.Event, row []string, colIndex map[string]int) {
		mapSrumBase(e, row, colIndex, sourceType)
	}
}
