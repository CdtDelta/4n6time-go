package jsonlparser

import (
	"fmt"
	"testing"
)

// plasoDateTimes holds synthetic date_time objects with the timestamp Plaso
// writes for each. They were generated with dfdatetime 20261027 (Plaso
// 20261027): the object from CopyToSerializableDict, the timestamp from
// GetPlasoTimestamp.
var plasoDateTimes = []struct {
	dateTime  string
	timestamp int64
	want      string
}{
	{`{"__class_name__": "PosixTime", "timestamp": 1705312200}`, 1705312200000000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "PosixTime", "timestamp": -1}`, -1000000, "1969-12-31 23:59:59"},
	{`{"__class_name__": "PosixTimeInMilliseconds", "timestamp": 1705312200999}`, 1705312200999000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "PosixTimeInMilliseconds", "timestamp": -1500}`, -1500000, "1969-12-31 23:59:58"},
	{`{"__class_name__": "PosixTimeInMicroseconds", "timestamp": 1705312200999999}`, 1705312200999999, "2024-01-15 09:50:00"},
	{`{"__class_name__": "PosixTimeInMicroseconds", "timestamp": -1}`, -1, "1969-12-31 23:59:59"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "timestamp": 1705312200123456789}`, 1705312200123457, "2024-01-15 09:50:00"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "timestamp": 1705312200999999999}`, 1705312201000000, "2024-01-15 09:50:01"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "timestamp": -1500000000}`, -1500000, "1969-12-31 23:59:58"},
	{`{"__class_name__": "APFSTime", "timestamp": 1705312200000000005}`, 1705312200000000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "JavaTime", "timestamp": 1705312200001}`, 1705312200001000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "Filetime", "timestamp": 132500000000000000}`, 1605526400000000, "2020-11-16 11:33:20"},
	{`{"__class_name__": "Filetime", "timestamp": 133497858005999999}`, 1705312200600000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "WebKitTime", "timestamp": 13349785800123456}`, 1705312200123456, "2024-01-15 09:50:00"},
	{`{"__class_name__": "UUIDTime", "timestamp": 139245858001234567}`, 1705293000123457, "2024-01-15 04:30:00"},
	{`{"__class_name__": "DotNetDateTime", "timestamp": 638409090001234567}`, 1705312200123457, "2024-01-15 09:50:00"},
	{`{"__class_name__": "HFSTime", "timestamp": 3788157000}`, 1705312200000000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "FATTimestamp", "timestamp": 138977940050}`, 1705312200500000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "CocoaTime", "timestamp": 727005000.75}`, 1705312200750000, "2024-01-15 09:50:00"},
	{`{"__class_name__": "DelphiDateTime", "timestamp": 45306.409722}`, 1705312199980800, "2024-01-15 09:49:59"},
	{`{"__class_name__": "OLEAutomationDate", "timestamp": 45306.409722}`, 1705312199980800, "2024-01-15 09:49:59"},
	{`{"__class_name__": "TimeElements", "time_elements_tuple": [2024, 1, 15, 22, 50, 7]}`, 1705359007000000, "2024-01-15 22:50:07"},
	{`{"__class_name__": "TimeElementsInMilliseconds", "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999]}`, 1705359007999000, "2024-01-15 22:50:07"},
	{`{"__class_name__": "TimeElementsInMicroseconds", "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999999]}`, 1705359007999999, "2024-01-15 22:50:07"},
	{`{"__class_name__": "TimeElementsInNanoseconds", "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999999999]}`, 1705359008000000, "2024-01-15 22:50:08"},
	{`{"__class_name__": "TimeElementsInMicroseconds", "time_elements_tuple": [1969, 12, 31, 23, 59, 59, 500000]}`, -500000, "1969-12-31 23:59:59"},
	{`{"__class_name__": "PosixTime", "time_zone_offset": -300, "timestamp": 1705312200}`, 1705330200000000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "PosixTime", "time_zone_offset": -300, "timestamp": -1}`, 17999000000, "1970-01-01 04:59:59"},
	{`{"__class_name__": "PosixTimeInMilliseconds", "time_zone_offset": -300, "timestamp": 1705312200999}`, 1705330200999000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "PosixTimeInMilliseconds", "time_zone_offset": -300, "timestamp": -1500}`, 17998500000, "1970-01-01 04:59:58"},
	{`{"__class_name__": "PosixTimeInMicroseconds", "time_zone_offset": -300, "timestamp": 1705312200999999}`, 1705330200999999, "2024-01-15 14:50:00"},
	{`{"__class_name__": "PosixTimeInMicroseconds", "time_zone_offset": -300, "timestamp": -1}`, 17999999999, "1970-01-01 04:59:59"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "time_zone_offset": -300, "timestamp": 1705312200123456789}`, 1705330200123457, "2024-01-15 14:50:00"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "time_zone_offset": -300, "timestamp": 1705312200999999999}`, 1705330201000000, "2024-01-15 14:50:01"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "time_zone_offset": -300, "timestamp": -1500000000}`, 17998500000, "1970-01-01 04:59:58"},
	{`{"__class_name__": "APFSTime", "time_zone_offset": -300, "timestamp": 1705312200000000005}`, 1705330200000000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "JavaTime", "time_zone_offset": -300, "timestamp": 1705312200001}`, 1705330200001000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "Filetime", "time_zone_offset": -300, "timestamp": 132500000000000000}`, 1605544400000000, "2020-11-16 16:33:20"},
	{`{"__class_name__": "Filetime", "time_zone_offset": -300, "timestamp": 133497858005999999}`, 1705330200600000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "WebKitTime", "time_zone_offset": -300, "timestamp": 13349785800123456}`, 1705330200123456, "2024-01-15 14:50:00"},
	{`{"__class_name__": "UUIDTime", "time_zone_offset": -300, "timestamp": 139245858001234567}`, 1705311000123457, "2024-01-15 09:30:00"},
	{`{"__class_name__": "DotNetDateTime", "time_zone_offset": -300, "timestamp": 638409090001234567}`, 1705330200123457, "2024-01-15 14:50:00"},
	{`{"__class_name__": "HFSTime", "time_zone_offset": -300, "timestamp": 3788157000}`, 1705330200000000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "FATTimestamp", "time_zone_offset": -300, "timestamp": 138977940050}`, 1705330200500000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "CocoaTime", "time_zone_offset": -300, "timestamp": 727005000.75}`, 1705330200750000, "2024-01-15 14:50:00"},
	{`{"__class_name__": "DelphiDateTime", "time_zone_offset": -300, "timestamp": 45306.409722}`, 1705330199980800, "2024-01-15 14:49:59"},
	{`{"__class_name__": "OLEAutomationDate", "time_zone_offset": -300, "timestamp": 45306.409722}`, 1705330199980800, "2024-01-15 14:49:59"},
	{`{"__class_name__": "TimeElements", "time_zone_offset": -300, "time_elements_tuple": [2024, 1, 15, 22, 50, 7]}`, 1705377007000000, "2024-01-16 03:50:07"},
	{`{"__class_name__": "TimeElementsInMilliseconds", "time_zone_offset": -300, "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999]}`, 1705377007999000, "2024-01-16 03:50:07"},
	{`{"__class_name__": "TimeElementsInMicroseconds", "time_zone_offset": -300, "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999999]}`, 1705377007999999, "2024-01-16 03:50:07"},
	{`{"__class_name__": "TimeElementsInNanoseconds", "time_zone_offset": -300, "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999999999]}`, 1705377008000000, "2024-01-16 03:50:08"},
	{`{"__class_name__": "TimeElementsInMicroseconds", "time_zone_offset": -300, "time_elements_tuple": [1969, 12, 31, 23, 59, 59, 500000]}`, 17999500000, "1970-01-01 04:59:59"},
	{`{"__class_name__": "PosixTime", "time_zone_offset": 330, "timestamp": 1705312200}`, 1705292400000000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "PosixTime", "time_zone_offset": 330, "timestamp": -1}`, -19801000000, "1969-12-31 18:29:59"},
	{`{"__class_name__": "PosixTimeInMilliseconds", "time_zone_offset": 330, "timestamp": 1705312200999}`, 1705292400999000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "PosixTimeInMilliseconds", "time_zone_offset": 330, "timestamp": -1500}`, -19801500000, "1969-12-31 18:29:58"},
	{`{"__class_name__": "PosixTimeInMicroseconds", "time_zone_offset": 330, "timestamp": 1705312200999999}`, 1705292400999999, "2024-01-15 04:20:00"},
	{`{"__class_name__": "PosixTimeInMicroseconds", "time_zone_offset": 330, "timestamp": -1}`, -19800000001, "1969-12-31 18:29:59"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "time_zone_offset": 330, "timestamp": 1705312200123456789}`, 1705292400123457, "2024-01-15 04:20:00"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "time_zone_offset": 330, "timestamp": 1705312200999999999}`, 1705292401000000, "2024-01-15 04:20:01"},
	{`{"__class_name__": "PosixTimeInNanoseconds", "time_zone_offset": 330, "timestamp": -1500000000}`, -19801500000, "1969-12-31 18:29:58"},
	{`{"__class_name__": "APFSTime", "time_zone_offset": 330, "timestamp": 1705312200000000005}`, 1705292400000000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "JavaTime", "time_zone_offset": 330, "timestamp": 1705312200001}`, 1705292400001000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "Filetime", "time_zone_offset": 330, "timestamp": 132500000000000000}`, 1605506600000000, "2020-11-16 06:03:20"},
	{`{"__class_name__": "Filetime", "time_zone_offset": 330, "timestamp": 133497858005999999}`, 1705292400600000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "WebKitTime", "time_zone_offset": 330, "timestamp": 13349785800123456}`, 1705292400123456, "2024-01-15 04:20:00"},
	{`{"__class_name__": "UUIDTime", "time_zone_offset": 330, "timestamp": 139245858001234567}`, 1705273200123457, "2024-01-14 23:00:00"},
	{`{"__class_name__": "DotNetDateTime", "time_zone_offset": 330, "timestamp": 638409090001234567}`, 1705292400123457, "2024-01-15 04:20:00"},
	{`{"__class_name__": "HFSTime", "time_zone_offset": 330, "timestamp": 3788157000}`, 1705292400000000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "FATTimestamp", "time_zone_offset": 330, "timestamp": 138977940050}`, 1705292400500000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "CocoaTime", "time_zone_offset": 330, "timestamp": 727005000.75}`, 1705292400750000, "2024-01-15 04:20:00"},
	{`{"__class_name__": "DelphiDateTime", "time_zone_offset": 330, "timestamp": 45306.409722}`, 1705292399980800, "2024-01-15 04:19:59"},
	{`{"__class_name__": "OLEAutomationDate", "time_zone_offset": 330, "timestamp": 45306.409722}`, 1705292399980800, "2024-01-15 04:19:59"},
	{`{"__class_name__": "TimeElements", "time_zone_offset": 330, "time_elements_tuple": [2024, 1, 15, 22, 50, 7]}`, 1705339207000000, "2024-01-15 17:20:07"},
	{`{"__class_name__": "TimeElementsInMilliseconds", "time_zone_offset": 330, "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999]}`, 1705339207999000, "2024-01-15 17:20:07"},
	{`{"__class_name__": "TimeElementsInMicroseconds", "time_zone_offset": 330, "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999999]}`, 1705339207999999, "2024-01-15 17:20:07"},
	{`{"__class_name__": "TimeElementsInNanoseconds", "time_zone_offset": 330, "time_elements_tuple": [2024, 1, 15, 22, 50, 7, 999999999]}`, 1705339208000000, "2024-01-15 17:20:08"},
	{`{"__class_name__": "TimeElementsInMicroseconds", "time_zone_offset": 330, "time_elements_tuple": [1969, 12, 31, 23, 59, 59, 500000]}`, -19800500000, "1969-12-31 18:29:59"},
}

func readRawEventDatetime(t *testing.T, dateTime, extra string) string {
	t.Helper()
	line := fmt.Sprintf(`{"__container_type__": "event", "__type__": "AttributeContainer", "data_type": "test:event", "date_time": %s, "message": "m", "parser": "p", "timestamp_desc": "Creation Time"%s}`, dateTime, extra)
	path := writeTempFile(t, "test.jsonl", line+"\n")
	if err := ValidateFile(path); err != nil {
		t.Fatalf("ValidateFile: %v", err)
	}
	result, err := ReadEvents(path, nil)
	if err != nil {
		t.Fatalf("ReadEvents: %v", err)
	}
	if result.Count != 1 {
		t.Fatalf("count = %d, want 1", result.Count)
	}
	return result.Events[0].Datetime
}

// The top-level timestamp and the date_time fallback must agree for every class.
func TestRawPlasoDatetime_MatchesPlaso(t *testing.T) {
	for _, tc := range plasoDateTimes {
		if got := readRawEventDatetime(t, tc.dateTime, fmt.Sprintf(`, "timestamp": %d`, tc.timestamp)); got != tc.want {
			t.Errorf("with timestamp: %s = %q, want %q", tc.dateTime, got, tc.want)
		}
		if got := readRawEventDatetime(t, tc.dateTime, ""); got != tc.want {
			t.Errorf("without timestamp: %s = %q, want %q", tc.dateTime, got, tc.want)
		}
	}
}

func TestRawPlasoDatetime_Other(t *testing.T) {
	tests := []struct {
		name, dateTime, extra, want string
	}{
		{"unknown class uses timestamp", `{"__class_name__": "FutureTime", "x": 1}`, `, "timestamp": 1705312200000000`, "2024-01-15 09:50:00"},
		{"unknown class is not guessed", `{"__class_name__": "FutureTime", "timestamp": 1705312200000000000}`, "", ""},
		{"null timestamp falls back", `{"__class_name__": "PosixTime", "timestamp": 1705312200}`, `, "timestamp": null`, "2024-01-15 09:50:00"},
		{"NotSet", `{"__class_name__": "NotSet", "string": "Not set"}`, `, "timestamp": 0`, "Not a time"},
		{"InvalidTime", `{"__class_name__": "InvalidTime", "string": "Invalid"}`, `, "timestamp": 0`, "Not a time"},
		{"Never", `{"__class_name__": "Never", "string": "Never"}`, `, "timestamp": 0`, "Not a time"},
		{"zero Filetime", `{"__class_name__": "Filetime", "timestamp": 0}`, `, "timestamp": -11644473600000000`, "Not a time"},
		{"Unix epoch is a time", `{"__class_name__": "PosixTime", "timestamp": 0}`, `, "timestamp": 0`, "1970-01-01 00:00:00"},
		{"out of range", `{"__class_name__": "PosixTime", "timestamp": 9000000000000}`, `, "timestamp": 9000000000000000000`, "Not a time"},
		{"invalid month", `{"__class_name__": "TimeElements", "time_elements_tuple": [2024, 13, 1, 0, 0, 0]}`, "", ""},
		{"short tuple", `{"__class_name__": "TimeElementsInMicroseconds", "time_elements_tuple": [2024, 1, 1, 0, 0, 0]}`, "", ""},
		{"delta", `{"__class_name__": "TimeElements", "is_delta": true, "time_elements_tuple": [1, 1, 1, 0, 0, 0]}`, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := readRawEventDatetime(t, tc.dateTime, tc.extra); got != tc.want {
				t.Errorf("datetime = %q, want %q", got, tc.want)
			}
		})
	}
}

// Plaso releases such as 20200717 have no date_time object on events.
func TestReadEvents_NoDateTimeObject(t *testing.T) {
	path := writeTempFile(t, "old.jsonl",
		`{"data_type": "test:a", "timestamp": 0, "timestamp_desc": "Not a time", "message": "unset", "parser": "p"}`+"\n"+
			`{"data_type": "test:a", "timestamp": 0, "timestamp_desc": "Creation Time", "message": "epoch", "parser": "p"}`+"\n")
	result, err := ReadEvents(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"Not a time", "1970-01-01 00:00:00"} {
		if got := result.Events[i].Datetime; got != want {
			t.Errorf("%s datetime = %q, want %q", result.Events[i].Desc, got, want)
		}
	}
}

func TestReadEvents_EventTagObject(t *testing.T) {
	path := writeTempFile(t, "tag.jsonl", `{"data_type": "test:a", "date_time": {"__class_name__": "PosixTime", "timestamp": 1}, "timestamp": 1000000, "message": "m", "parser": "p", "tag": {"__container_type__": "event_tag", "__type__": "AttributeContainer", "labels": ["malware", "review"]}}`+"\n")
	result, err := ReadEvents(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Events[0].Tag; got != "malware, review" {
		t.Errorf("tag = %q, want %q", got, "malware, review")
	}
}
