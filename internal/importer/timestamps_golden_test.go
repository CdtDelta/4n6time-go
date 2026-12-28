package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cdtdelta/4n6time/internal/model"
)

// The golden timestamp tests import one small file per format through the
// real import path (detection, parser, gate, SQLite) and compare what was
// stored with a hand-written table. Each file holds the awkward values the
// code review fed the parsers (findings V1 to V6): offsets, ISO forms,
// impossible dates, junk text, and empty markers.
//
// stored is the datetime as the grid shows it, "" for no time. raw is text
// the event's extra field must hold, for values that were not a time.

type goldenEvent struct {
	desc   string
	stored string
	raw    string
}

type goldenFile struct {
	name    string
	file    string
	content string
	events  []goldenEvent
	// unparseable is the import's count of timestamp values that were not
	// a time: the events stored with no time plus the values a parser
	// skipped.
	unparseable int64
	summary     model.ImportSummary
}

const l2tGoldenHeader = "date,time,timezone,MACB,source,sourcetype,type,user,host,short,desc,version,filename,inode,notes,format,extra\n"

func l2tGoldenRow(date, clock, desc string) string {
	return date + "," + clock + ",UTC,M...,FILE,NTFS,Modified,-,HOST,short," + desc + ",2,/f,1,-,fmt,-\n"
}

var goldenFiles = []goldenFile{
	{
		name: "L2T CSV",
		file: "l2t.csv",
		content: l2tGoldenHeader +
			l2tGoldenRow("02/03/2024", "10:00:00", "l2t good") +
			l2tGoldenRow("02/03/2024", "1:02:03", "l2t one digit hour") +
			l2tGoldenRow("02/03/2024", "25:00:00", "l2t bad time") +
			l2tGoldenRow("13/45/2024", "10:00:00", "l2t bad date") +
			l2tGoldenRow("00/00/0000", "00:00:00", "l2t zero date") +
			l2tGoldenRow("12/31/1969", "23:59:59", "l2t before 1970"),
		events: []goldenEvent{
			{"l2t good", "2024-02-03T10:00:00Z", ""},
			{"l2t one digit hour", "2024-02-03T01:02:03Z", ""},
			{"l2t bad time", "", "02/03/2024 25:00:00"},
			{"l2t bad date", "", "13/45/2024 10:00:00"},
			{"l2t zero date", "", ""},
			{"l2t before 1970", "1969-12-31T23:59:59Z", ""},
		},
		summary: model.ImportSummary{
			Dated: 3, Undated: 3, Unparseable: 2, OutOfRange: 1,
			Earliest: "1969-12-31 23:59:59", Latest: "2024-02-03 10:00:00",
		},
	},
	{
		name: "dynamic CSV",
		file: "dynamic.csv",
		content: "datetime,timestamp_desc,source,source_long,message,parser,display_name,tag\n" +
			"2024-02-03T10:00:00+00:00,Creation Time,FILE,File stat,dyn good,filestat,OS:/f,-\n" +
			"2024-02-03T10:00:00-05:00,Creation Time,FILE,File stat,dyn offset,filestat,OS:/f,-\n" +
			"garbage value that is long enough,Creation Time,FILE,File stat,dyn garbage,filestat,OS:/f,-\n" +
			"1706954400,Creation Time,FILE,File stat,dyn epoch,filestat,OS:/f,-\n" +
			"02/03/2024 10:00:00,Creation Time,FILE,File stat,dyn us date,filestat,OS:/f,-\n" +
			"0000-00-00T00:00:00+00:00,Creation Time,FILE,File stat,dyn zero,filestat,OS:/f,-\n" +
			"Not a time,Creation Time,FILE,File stat,dyn not a time,filestat,OS:/f,-\n",
		events: []goldenEvent{
			{"dyn good", "2024-02-03T10:00:00Z", ""},
			{"dyn offset", "2024-02-03T15:00:00Z", ""},
			{"dyn garbage", "", "garbage value that is long enough"},
			{"dyn epoch", "", "1706954400"},
			{"dyn us date", "", "02/03/2024 10:00:00"},
			{"dyn zero", "", ""},
			{"dyn not a time", "", ""},
		},
		summary: model.ImportSummary{
			Dated: 2, Undated: 5, Unparseable: 3,
			Earliest: "2024-02-03 10:00:00", Latest: "2024-02-03 15:00:00",
		},
	},
	{
		name: "Plaso JSONL",
		file: "plaso.jsonl",
		content: `{"datetime": "2024-02-03T10:00:00+00:00", "timestamp_desc": "Creation Time", "message": "json good", "parser": "p", "data_type": "test:a"}` + "\n" +
			`{"datetime": "2024-02-03T10:00:00.500000-05:00", "timestamp_desc": "Creation Time", "message": "json offset", "parser": "p", "data_type": "test:a"}` + "\n" +
			`{"datetime": "the third of February", "timestamp_desc": "Creation Time", "message": "json words", "parser": "p", "data_type": "test:a"}` + "\n" +
			`{"datetime": "2024-13-45T99:99:99+00:00", "timestamp_desc": "Creation Time", "message": "json impossible", "parser": "p", "data_type": "test:a"}` + "\n" +
			`{"datetime": "Not a time", "timestamp_desc": "Not a time", "message": "json not a time", "parser": "p", "data_type": "test:a"}` + "\n",
		events: []goldenEvent{
			{"json good", "2024-02-03T10:00:00Z", ""},
			{"json offset", "2024-02-03T15:00:00Z", ""},
			{"json words", "", "the third of February"},
			{"json impossible", "", "2024-13-45T99:99:99+00:00"},
			{"json not a time", "", ""},
		},
		summary: model.ImportSummary{
			Dated: 2, Undated: 3, Unparseable: 2,
			Earliest: "2024-02-03 10:00:00", Latest: "2024-02-03 15:00:00",
		},
	},
	{
		name: "TLN",
		file: "events.tln",
		content: "Time|Source|Host|User|Description\n" +
			"1706954400|FILE|HOST|alice|tln good\n" +
			"-86400|FILE|HOST|alice|tln before 1970\n" +
			"0|FILE|HOST|alice|tln zero\n" +
			"abc|FILE|HOST|alice|tln words\n" +
			"99999999999999999|FILE|HOST|alice|tln too large\n",
		events: []goldenEvent{
			{"tln good", "2024-02-03T10:00:00Z", ""},
			{"tln before 1970", "1969-12-31T00:00:00Z", ""},
			{"tln zero", "", ""},
			{"tln words", "", "abc"},
			{"tln too large", "", "99999999999999999"},
		},
		summary: model.ImportSummary{
			Dated: 2, Undated: 3, Unparseable: 2, OutOfRange: 1,
			Earliest: "1969-12-31 00:00:00", Latest: "2024-02-03 10:00:00",
		},
	},
}

func TestGoldenTimestamps(t *testing.T) {
	for _, g := range goldenFiles {
		t.Run(g.name, func(t *testing.T) {
			store := openTestStore(t)
			path := filepath.Join(t.TempDir(), g.file)
			if err := os.WriteFile(path, []byte(g.content), 0o644); err != nil {
				t.Fatal(err)
			}
			format, label, err := DetectFile(path)
			if err != nil {
				t.Fatalf("DetectFile: %v", err)
			}
			p := &Progress{}
			res, err := ImportFile(path, format, label, "", store, p, nil)
			if err != nil {
				t.Fatalf("ImportFile: %v", err)
			}

			events, err := store.QueryEvents("", nil, "", 0, 0)
			if err != nil {
				t.Fatalf("QueryEvents: %v", err)
			}
			byDesc := map[string]*model.Event{}
			for _, e := range events {
				byDesc[e.Desc] = e
			}
			if len(events) != len(g.events) {
				t.Errorf("%d events stored, want %d", len(events), len(g.events))
			}
			for _, want := range g.events {
				e := byDesc[want.desc]
				if e == nil {
					t.Errorf("%s: no event stored", want.desc)
					continue
				}
				if e.Datetime != want.stored {
					t.Errorf("%s: datetime %q, want %q", want.desc, e.Datetime, want.stored)
				}
				note := unparsedDatetimeKey + ": " + want.raw
				if want.raw != "" && !strings.Contains(e.Extra, note) {
					t.Errorf("%s: extra %q does not keep %q", want.desc, e.Extra, note)
				}
				if want.raw == "" && strings.Contains(e.Extra, unparsedDatetimeKey) {
					t.Errorf("%s: extra %q has an unparsed datetime note", want.desc, e.Extra)
				}
			}

			if res.Summary != g.summary {
				t.Errorf("summary\n got %+v\nwant %+v", res.Summary, g.summary)
			}
			if res.Unparseable != int(g.summary.Unparseable) || p.Unparseable != int(g.summary.Unparseable) {
				t.Errorf("unparseable: result %d, progress %d, want %d", res.Unparseable, p.Unparseable, g.summary.Unparseable)
			}
			if int(g.summary.Unparseable) > 0 && len(p.UnparseableExamples) == 0 {
				t.Error("no examples for the unparseable values")
			}

			// The summary is stored with the import record.
			records, err := store.GetImports()
			if err != nil || len(records) != 1 {
				t.Fatalf("GetImports: %v, %d records", err, len(records))
			}
			if records[0].Summary == nil || *records[0].Summary != g.summary {
				t.Errorf("stored summary %+v, want %+v", records[0].Summary, g.summary)
			}
		})
	}
}

// TestGoldenTimestampsEZTools covers the format that makes one event per
// timestamp column: a value that is not a time makes no event, and is counted.
func TestGoldenTimestampsEZTools(t *testing.T) {
	header := "SourceFilename,SourceCreated,SourceModified,SourceAccessed,ExecutableName,Hash,Size,Version,RunCount,LastRun,PreviousRun0,PreviousRun1,PreviousRun2,PreviousRun3,PreviousRun4,PreviousRun5,PreviousRun6,Volume0Name,Volume0Serial,Volume0Created,Volume1Name,Volume1Serial,Volume1Created,Directories,FilesLoaded,ParsingError\n"
	// SourceCreated has an offset, SourceModified is ISO, SourceAccessed is
	// an impossible date, LastRun is canonical, PreviousRun0 is unset.
	row := `C:\Windows\Prefetch\A.EXE-1.pf,02/03/2024 10:00:00 -05:00,2024-02-03T10:00:00Z,2024-13-45 99:99:99,A.EXE,1,1,10,1,2024-02-03 11:00:00.1234567,0001-01-01 00:00:00,,,,,,,,,,,,,,,` + "\n"
	store := openTestStore(t)
	path := filepath.Join(t.TempDir(), "20240203_PECmd_Output.csv")
	if err := os.WriteFile(path, []byte(header+row), 0o644); err != nil {
		t.Fatal(err)
	}
	format, label, err := DetectFile(path)
	if err != nil {
		t.Fatalf("DetectFile: %v", err)
	}
	p := &Progress{}
	res, err := ImportFile(path, format, label, "", store, p, nil)
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	events, err := store.QueryEvents("", nil, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range events {
		got[e.Type] = e.Datetime
	}
	want := map[string]string{
		"SourceCreated":  "2024-02-03T15:00:00Z",
		"SourceModified": "2024-02-03T10:00:00Z",
		"LastRun":        "2024-02-03T11:00:00Z",
	}
	if len(got) != len(want) {
		t.Errorf("events by timestamp column: %v, want %v", got, want)
	}
	for col, dt := range want {
		if got[col] != dt {
			t.Errorf("%s: %q, want %q", col, got[col], dt)
		}
	}
	wantSummary := model.ImportSummary{
		Dated: 3, Unparseable: 1,
		Earliest: "2024-02-03 10:00:00", Latest: "2024-02-03 15:00:00",
	}
	if res.Summary != wantSummary {
		t.Errorf("summary\n got %+v\nwant %+v", res.Summary, wantSummary)
	}
	if len(p.UnparseableExamples) != 1 || !strings.Contains(p.UnparseableExamples[0], "SourceAccessed") {
		t.Errorf("examples = %v", p.UnparseableExamples)
	}
}

// TestGateCleansText checks that bytes PostgreSQL would reject are fixed
// before insert, and counted.
func TestGateCleansText(t *testing.T) {
	g := newGate(plausibleFrom)
	e := &model.Event{Datetime: "2024-02-03 10:00:00", Desc: "bad \xff byte", Filename: "nul\x00here", Host: "fine"}
	g.check(e)
	if e.Desc != "bad \uFFFD byte" || e.Filename != "nulhere" || e.Host != "fine" {
		t.Errorf("cleaned event: desc %q, filename %q, host %q", e.Desc, e.Filename, e.Host)
	}
	clean := &model.Event{Datetime: "2024-02-03 10:00:00", Desc: "ok"}
	g.check(clean)
	if g.summary.TextCleaned != 1 {
		t.Errorf("TextCleaned = %d, want 1", g.summary.TextCleaned)
	}
}
