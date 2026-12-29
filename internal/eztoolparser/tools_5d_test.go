package eztoolparser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/model"
	"github.com/cdtdelta/4n6time/internal/timeparse"
)

const bom = "\xef\xbb\xbf"

const i30CSV = bom + "Offset,FromSlack,SelfMftEntry,SelfMftSequence,FileName,Flags,NameType,ParentMftEntry,ParentMftSequence,CreatedOn,ContentModifiedOn,RecordModifiedOn,LastAccessedOn,PhysicalSize,LogicalSize,SourceFile,ParentPath\r\n" +
	"64,False,2757,1,appraiser,IsDirectory,Posix,2756,1,2024-04-01 07:26:06.9265276,2024-11-18 19:15:46.5189348,2024-11-18 19:15:46.5189348,2024-11-23 05:14:02.1288556,0,0,D:\\Cases\\I30_appcompat,\r\n" +
	"168,True,2759,1,gone.exe,Archive,Windows,2756,1,2024-04-01 07:26:06.9265276,,,,0,0,D:\\Cases\\I30_appcompat,.\\Windows\\appcompat\r\n"

const sumClientsCSV = bom + "RoleGuid,RoleDescription,AuthenticatedUserName,TotalAccesses,InsertDate,LastAccess,IpAddress,ClientName,TenantId,SourceFile,SourceDirectory\r\n" +
	"ad495fc3-0eaa-413d-ba7d-8b13fa7ec598,Active Directory Domain Services,branchoffice\\desktop-001$,2900,2024-01-01 00:05:25,2024-02-09 22:40:45,10.44.24.1,,c734fe2b-baff-4225-bc2c-288772f77cc1,Current.mdb,D:\\Cases\\Sum\\\r\n"

const sumClientsDetailedCSV = bom + "Date,Count,DayNumber,RoleGuid,RoleDescription,AuthenticatedUserName,TotalAccesses,InsertDate,LastAccess,IpAddress,ClientName,TenantId,SourceFile,SourceDirectory\r\n" +
	"2024-01-01,1330,1,ad495fc3-0eaa-413d-ba7d-8b13fa7ec598,Active Directory Domain Services,branchoffice\\desktop-001$,2900,2024-01-01 00:05:25,2024-02-09 22:40:45,10.44.24.1,,c734fe2b-baff-4225-bc2c-288772f77cc1,Current.mdb,D:\\Cases\\Sum\\\r\n" +
	"2024-01-02,1214,2,ad495fc3-0eaa-413d-ba7d-8b13fa7ec598,Active Directory Domain Services,branchoffice\\desktop-001$,2900,2024-01-01 00:05:25,2024-02-09 22:40:45,10.44.24.1,,c734fe2b-baff-4225-bc2c-288772f77cc1,Current.mdb,D:\\Cases\\Sum\\\r\n"

const sumDnsInfoCSV = bom + "HostName,Address,LastSeen,SourceFile,SourceDirectory\r\n" +
	"Desktop-001,10.44.24.1,2024-02-09 09:02:08,Current.mdb,D:\\Cases\\Sum\\\r\n"

const sumRoleAccessesCSV = bom + "RoleGuid,RoleDescription,FirstSeen,LastSeen,SourceFile,SourceDirectory\r\n" +
	"10a9226f-50ee-49d8-a393-9a501d47ce04,File Server,2024-01-01 00:00:22,2024-02-09 22:54:54,Current.mdb,D:\\Cases\\Sum\\\r\n"

const sumSystemIdentInfoHeader = "CreationTime,OsMajor,OsMinor,OsBuild,SystemDnsHostName,SystemDomainName,SystemManufacturer,SystemProductName,SystemSerialNumber,SystemSmbiosUuid,OsSerialNumber,OsLastBootUpTime,OsCountryCode,OsCurrentTimeZone,OsDaylightInEffect,OsProductType,OsSuiteMask,OsPlatformId,ServicePackMajor,ServicePackMinor,PhysicalProcessorCount,CoresPerPhysicalProcessor,LogicalProcessorsPerPhysicalProcessor,MaximumMemory,SourceDirectory\r\n"

const sumSystemIdentInfoCSV = bom + sumSystemIdentInfoHeader +
	"2023-09-24 20:34:11,10,0,20348,WIN-NI9FBK23SLO,WORKGROUP,innotek GmbH,VirtualBox,0,4972CE0B,00453-60003,20230924064606.405328-420,1,-420,True,3,272,2,0,0,1,1,1,0,D:\\Cases\\Sum\\\r\n" +
	"2023-09-24 15:35:34,10,0,20348,WIN-NI9FBK23SLO,branchoffice.example.com,innotek GmbH,VirtualBox,0,4972CE0B,00453-60003,20231020080007.500000+060,1,60,True,2,272,2,0,0,1,1,1,0,D:\\Cases\\Sum\\\r\n" +
	"2023-10-30 08:02:30,10,0,20348,WIN-NI9FBK23SLO,branchoffice.example.com,innotek GmbH,VirtualBox,0,4972CE0B,00453-60003,last tuesday,1,0,False,2,272,2,0,0,1,1,1,0,D:\\Cases\\Sum\\\r\n"

const sumRoleInfosCSV = bom + "RoleGuid,RoleName,ProductName,SourceDirectory\r\n" +
	"48eed6b2-9cdc-4358-b5a5-8dea3b2f3f6a,DHCP Server,0997dbd9-4db4-49aa-8ec5-8f5c6ae1c870,D:\\Cases\\Sum\\\r\n"

const sumChainedDbInfoCSV = bom + "Year,FileName,SourceDirectory\r\n" +
	"2023,{F4C26D1E-7E42-4BD2-AC07-F321BA0B1A1B}.mdb,D:\\Cases\\Sum\\\r\n"

const recentFileCacheCSV = "SourceFile,SourceCreated,SourceModified,SourceAccessed,Filename\r\n" +
	"D:\\Cases\\RecentFileCache.bcf,2009-07-14 05:08:52,2020-04-22 01:22:59,2026-12-29 18:16:26,c:\\windows\\system32\\services.exe\r\n" +
	"D:\\Cases\\RecentFileCache.bcf,2009-07-14 05:08:52,2020-04-22 01:22:59,2026-12-29 18:16:26,c:\\windows\\system32\\lsass.exe\r\n"

// read5d writes content as a file and reads it back as the tool want.
func read5d(t *testing.T, name, content, want string) *ReadResult {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	tool, err := DetectTool(path)
	if err != nil || tool != want {
		t.Fatalf("DetectTool = %q, %v; want %q", tool, err, want)
	}
	res, err := ReadEvents(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Label != want {
		t.Fatalf("Label = %q, want %q", res.Label, want)
	}
	return res
}

// byType returns the one event of the given type among the first n events.
func byType(t *testing.T, events []*model.Event, typ string) *model.Event {
	t.Helper()
	for _, e := range events {
		if e.Type == typ {
			return e
		}
	}
	t.Fatalf("no %s event", typ)
	return nil
}

func TestMFTECmdI30(t *testing.T) {
	res := read5d(t, "20261229171039_MFTECmd_$I30_Output.csv", i30CSV, ToolMFTECmdI30)
	// Four times on the first row, one on the slack row.
	if res.Count != 5 || res.UnparseableTimestamps != 0 {
		t.Fatalf("%d events, %d unparseable; want 5 and 0", res.Count, res.UnparseableTimestamps)
	}
	want := map[string][2]string{
		"CreatedOn":         {"2024-04-01 07:26:06", "...B"},
		"ContentModifiedOn": {"2024-11-18 19:15:46", "M..."},
		"RecordModifiedOn":  {"2024-11-18 19:15:46", "..C."},
		"LastAccessedOn":    {"2024-11-23 05:14:02", ".A.."},
	}
	for typ, w := range want {
		e := byType(t, res.Events[:4], typ)
		if e.Datetime != w[0] || e.MACB != w[1] {
			t.Errorf("%s = %s %s, want %s %s", typ, e.Datetime, e.MACB, w[0], w[1])
		}
	}
	e := res.Events[0]
	if e.Source != "FILESYSTEM" || e.SourceType != "MFT Index" || e.Desc != "appraiser" ||
		e.Format != "eztool_mftecmd" || e.Notes != "" {
		t.Errorf("event = %s / %s / %q / %s / %q", e.Source, e.SourceType, e.Desc, e.Format, e.Notes)
	}
	for _, part := range []string{"SelfMftEntry: 2757", "ParentMftEntry: 2756", "Flags: IsDirectory", "FromSlack: False"} {
		if !strings.Contains(e.Extra, part) {
			t.Errorf("extra %q lacks %q", e.Extra, part)
		}
	}
	slack := res.Events[4]
	if slack.Desc != "gone.exe" || slack.Filename != `.\Windows\appcompat` || !strings.Contains(slack.Notes, "slack") {
		t.Errorf("slack event = %q / %q / %q", slack.Desc, slack.Filename, slack.Notes)
	}
}

func TestSumECmdClients(t *testing.T) {
	res := read5d(t, "20261229171916_SumECmd_DETAIL_Clients_Output.csv", sumClientsCSV, ToolSumECmdClients)
	if res.Count != 2 {
		t.Fatalf("%d events, want 2", res.Count)
	}
	first, last := byType(t, res.Events, "InsertDate"), byType(t, res.Events, "LastAccess")
	if first.Datetime != "2024-01-01 00:05:25" || last.Datetime != "2024-02-09 22:40:45" || last.MACB != ".A.." {
		t.Errorf("times = %s, %s (%s)", first.Datetime, last.Datetime, last.MACB)
	}
	if first.Source != "SUM" || first.SourceType != "SUM Client Access" || first.User != `branchoffice\desktop-001$` ||
		first.Desc != `branchoffice\desktop-001$ 10.44.24.1` || first.Notes != "Active Directory Domain Services" ||
		first.Filename != "Current.mdb" || first.Format != "eztool_sumecmd" {
		t.Errorf("event = %+v", *first)
	}
	if !strings.Contains(first.Extra, "IpAddress: 10.44.24.1") || !strings.Contains(first.Extra, "TotalAccesses: 2900") {
		t.Errorf("extra = %q", first.Extra)
	}
}

// ClientsDetailed is told from Clients by its per-day columns. Date has no
// time, so it is kept in the extra field and makes no event.
func TestSumECmdClientsDetailed(t *testing.T) {
	res := read5d(t, "20261229171916_SumECmd_DETAIL_ClientsDetailed_Output.csv", sumClientsDetailedCSV, ToolSumECmdClientsDetailed)
	if res.Count != 4 {
		t.Fatalf("%d events, want 4 (InsertDate and LastAccess of 2 rows)", res.Count)
	}
	for _, e := range res.Events {
		if e.Type != "InsertDate" && e.Type != "LastAccess" {
			t.Errorf("event of type %q", e.Type)
		}
	}
	if x := res.Events[2].Extra; !strings.Contains(x, "Date: 2024-01-02") || !strings.Contains(x, "Count: 1214") {
		t.Errorf("extra = %q", x)
	}
}

func TestSumECmdDnsInfoAndRoleAccesses(t *testing.T) {
	dns := read5d(t, "20261229171916_SumECmd_DETAIL_DnsInfo_Output.csv", sumDnsInfoCSV, ToolSumECmdDnsInfo)
	if dns.Count != 1 {
		t.Fatalf("DnsInfo: %d events, want 1", dns.Count)
	}
	if e := dns.Events[0]; e.Datetime != "2024-02-09 09:02:08" || e.Type != "LastSeen" || e.Host != "Desktop-001" ||
		e.Desc != "Desktop-001 10.44.24.1" || e.SourceType != "SUM DNS" {
		t.Errorf("DnsInfo event = %+v", *e)
	}
	roles := read5d(t, "20261229171916_SumECmd_DETAIL_RoleAccesses_Output.csv", sumRoleAccessesCSV, ToolSumECmdRoleAccesses)
	if roles.Count != 2 {
		t.Fatalf("RoleAccesses: %d events, want 2", roles.Count)
	}
	if e := byType(t, roles.Events, "FirstSeen"); e.Datetime != "2024-01-01 00:00:22" || e.Desc != "File Server" ||
		e.SourceType != "SUM Role Access" || !strings.Contains(e.Extra, "RoleGuid: 10a9226f") {
		t.Errorf("RoleAccesses event = %+v", *e)
	}
}

// OsLastBootUpTime is local time with an offset in minutes; it is stored in
// UTC like every other time.
func TestSumECmdSystemIdentInfo(t *testing.T) {
	res := read5d(t, "20261229171916_SumECmd_SUMMARY_SystemIdentInfo_Output.csv", sumSystemIdentInfoCSV, ToolSumECmdSystemIdentInfo)
	if res.Count != 5 || res.UnparseableTimestamps != 1 {
		t.Fatalf("%d events, %d unparseable; want 5 and 1", res.Count, res.UnparseableTimestamps)
	}
	var boots []string
	for _, e := range res.Events {
		if e.Type == "OsLastBootUpTime" {
			boots = append(boots, e.Datetime)
		}
	}
	if len(boots) != 2 || boots[0] != "2023-09-24 13:46:06" || boots[1] != "2023-10-20 07:00:07" {
		t.Errorf("boot times = %v, want 2023-09-24 13:46:06 and 2023-10-20 07:00:07", boots)
	}
	e := byType(t, res.Events, "CreationTime")
	if e.Datetime != "2023-09-24 20:34:11" || e.Host != "WIN-NI9FBK23SLO" || e.Desc != "WIN-NI9FBK23SLO WORKGROUP" ||
		e.Notes != "innotek GmbH VirtualBox" || !strings.Contains(e.Extra, "OsBuild: 20348") {
		t.Errorf("event = %+v", *e)
	}
}

func TestNormalizeWMIDatetime(t *testing.T) {
	for in, want := range map[string]string{
		"20230924064606.405328-420": "2023-09-24 13:46:06",
		"20231020080007.500000+060": "2023-10-20 07:00:07",
		"20231030080001.140575+000": "2023-10-30 08:00:01",
		"20240101003000.000000+060": "2023-12-31 23:30:00",
	} {
		if got, kind := normalizeWMIDatetime(in); got != want || kind != timeparse.Valid {
			t.Errorf("%s = %q, %v; want %q", in, got, kind, want)
		}
	}
	for _, in := range []string{"", "20230924064606.405328", "20230924064606.405328-4200", "20231340064606.405328-420",
		"20230924064606.405328*420", "20230924064606.405328-abc", "2023-09-24 06:46:06"} {
		if got, kind := normalizeWMIDatetime(in); got != "" || kind != timeparse.Invalid {
			t.Errorf("%q = %q, %v; want invalid", in, got, kind)
		}
	}
}

func TestSumECmdLookupTablesHaveNoTimestamps(t *testing.T) {
	for name, tc := range map[string][2]string{
		"20261229171916_SumECmd_SUMMARY_RoleInfos_Output.csv":     {sumRoleInfosCSV, ToolSumECmdRoleInfos},
		"20261229171916_SumECmd_SUMMARY_ChainedDbInfo_Output.csv": {sumChainedDbInfoCSV, ToolSumECmdChainedDbInfo},
	} {
		res := read5d(t, name, tc[0], tc[1])
		if res.Count != 0 {
			t.Errorf("%s: %d events, want none", tc[1], res.Count)
		}
		if _, ok := NoTimestampFormats[tc[1]]; !ok {
			t.Errorf("%s is not in NoTimestampFormats", tc[1])
		}
	}
	// The short headers are matched whole.
	path := filepath.Join(t.TempDir(), "other.csv")
	if err := os.WriteFile(path, []byte("Year,FileName,SourceDirectory,Size\n2023,a,b,1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if tool, err := DetectTool(path); err != nil || tool != "" {
		t.Errorf("DetectTool = %q, %v; want unrecognized", tool, err)
	}
}

// The cache has no time per program: one event each, at the cache file's
// last write, with the file's other two times in the extra field.
func TestRecentFileCacheParser(t *testing.T) {
	res := read5d(t, "20261229181626_RecentFileCacheParser_Output.csv", recentFileCacheCSV, ToolRecentFileCacheParser)
	if res.Count != 2 {
		t.Fatalf("%d events, want 2 (one per program)", res.Count)
	}
	e := res.Events[1]
	if e.Datetime != "2020-04-22 01:22:59" || e.Type != "SourceModified" || e.MACB != "M..." ||
		e.Source != "RECENTFILECACHE" || e.SourceType != "RecentFileCache Entry" ||
		e.Desc != `c:\windows\system32\lsass.exe` || e.Filename != `D:\Cases\RecentFileCache.bcf` ||
		e.Format != "eztool_recentfilecacheparser" || !strings.Contains(e.Notes, "not when this program ran") {
		t.Errorf("event = %+v", *e)
	}
	if !strings.Contains(e.Extra, "SourceCreated: 2009-07-14 05:08:52") || !strings.Contains(e.Extra, "SourceAccessed: 2026-12-29 18:16:26") {
		t.Errorf("extra = %q", e.Extra)
	}
}
