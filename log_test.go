package terset

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureLogOptions(v Value) (LogOptions, bool) {
	var o LogOptions
	obj, ok := v.ObjectVal()
	if !ok {
		return o, false
	}
	for _, m := range obj.Entries() {
		flag, ok := m.Value.BoolVal()
		switch m.Key {
		case "trimTrailingTabs":
			o.TrimTrailingTabs = flag
		case "shortBooleans":
			o.ShortBooleans = flag
		default:
			ok = false
		}
		if !ok {
			return o, false
		}
	}
	return o, true
}

// fixtureSlice reads a selector. It reports false for a shape LogSlice cannot
// hold: a fraction, text in place of a number, or a zero
// field of another kind, which Go cannot tell from a missing one.
func fixtureSlice(v Value) (LogSlice, bool) {
	var s LogSlice
	obj, ok := v.ObjectVal()
	if !ok {
		return s, false
	}
	for _, m := range obj.Entries() {
		if m.Key == "kind" {
			kind, _ := m.Value.StringVal()
			s.Kind = LogSliceKind(kind)
			continue
		}
		n, ok := m.Value.NumberVal()
		if !ok || n != float64(int(n)) {
			return s, false
		}
		if n == 0 && (m.Key == "count") == (s.Kind == SliceRange) {
			return s, false
		}
		switch m.Key {
		case "count":
			s.Count = int(n)
		case "start":
			s.Start = int(n)
		case "end":
			s.End = int(n)
		}
	}
	return s, true
}

func (f fixture) appendLog() (string, error) {
	if answer, ok := f.get("answer"); ok {
		text, _ := answer.StringVal()
		return AppendLogAnswer(f.str("log"), text)
	}
	records, _ := f.need("records").ArrayVal()
	return AppendLog(f.str("log"), records)
}

func logCode(err error) LogErrorCode {
	var typed *LogError
	if errors.As(err, &typed) {
		return typed.Code
	}
	return ""
}

func TestLogCases(t *testing.T) {
	dir := filepath.Join(conformanceDir(t), "log")
	for _, c := range loadCases(t, dir, "cases.json") {
		t.Run(c.str("name"), func(t *testing.T) {
			c.t = t
			text := c.str("log")
			header, _, _ := strings.Cut(text, "\n")
			columns, ok := fixtureColumns(t, c.need("columns"))
			options, ok2 := fixtureLogOptions(c.need("options"))
			if !ok || !ok2 {
				t.Fatal("bad fixture")
			}
			if got, err := CreateLog(columns, &options); err != nil || got != header+"\n" {
				t.Errorf("CreateLog: %q, %v", got, err)
			}
			log, err := ReadLog(text)
			if err != nil {
				t.Fatal(err)
			}
			if log.Options != options || len(log.Columns) != len(columns) {
				t.Errorf("ReadLog: %+v", log)
			}
			records, _ := recordValues(log.Records).ArrayVal()
			var stream bytes.Buffer
			if err := EncodeRowsStream(columns, records, &options, &stream); err != nil || stream.String() != text {
				t.Errorf("EncodeRowsStream: %q, %v", stream.String(), err)
			}
			rows := header + "\n"
			for _, r := range records {
				row, err := FormatLogRow(columns, r, &options)
				if err != nil {
					t.Fatal(err)
				}
				rows += row + "\n"
			}
			if rows != text {
				t.Errorf("FormatLogRow: %q", rows)
			}
			rules, err := LogRulesFor(text)
			fromHeader, err2 := RulesFor(header)
			if err != nil || err2 != nil || rules != fromHeader {
				t.Errorf("rules: %q, %v and %q, %v", rules, err, fromHeader, err2)
			}

			var got string
			switch kind := c.str("kind"); kind {
			case "read":
				if !recordValues(log.Records).Equal(c.need("records")) {
					t.Errorf("records: %s", mustJSON(t, recordValues(log.Records)))
				}
				return
			case "append":
				got, err = c.appendLog()
			case "slice":
				spec, ok := fixtureSlice(c.need("slice"))
				if !ok {
					t.Fatal("bad slice fixture")
				}
				got, err = SliceLog(text, spec)
			default:
				t.Fatalf("unknown kind %s", kind)
			}
			if err != nil || got != c.str("expected") {
				t.Errorf("got %q, %v\nwant %q", got, err, c.str("expected"))
			}
			if _, err := ReadLog(got); err != nil {
				t.Errorf("result does not read back: %v", err)
			}
		})
	}
}

func TestLogRejections(t *testing.T) {
	dir := filepath.Join(conformanceDir(t), "log")
	var untyped []string
	for _, c := range loadCases(t, dir, "rejections.json") {
		var err error
		ok := true
		switch kind := c.str("kind"); kind {
		case "read":
			_, err = ReadLog(c.str("log"))
		case "append":
			_, err = c.appendLog()
		case "slice":
			var spec LogSlice
			if spec, ok = fixtureSlice(c.need("slice")); ok {
				_, err = SliceLog(c.str("log"), spec)
			}
		case "create":
			columns, ok1 := fixtureColumns(t, c.need("columns"))
			options, ok2 := fixtureLogOptions(c.need("options"))
			if ok = ok1 && ok2; ok {
				_, err = CreateLog(columns, &options)
			}
		default:
			t.Fatalf("unknown kind %s", kind)
		}
		if !ok {
			untyped = append(untyped, c.str("name"))
			continue
		}
		if got := logCode(err); string(got) != c.str("error") {
			t.Errorf("%s: got %q (%v), want %q", c.str("name"), got, err, c.str("error"))
		}
	}
	// The Go types rule these four out at compile time.
	want := []string{
		"a fractional count", "a count written as text", "an extra slice field",
		"create with options that are not booleans",
	}
	if strings.Join(untyped, "\n") != strings.Join(want, "\n") {
		t.Errorf("fixtures the Go types cannot hold: %q", untyped)
	}
}

func TestSliceLogRejectsExtraFields(t *testing.T) {
	const log = "n:number\t@log\n1\n2\n3\n"
	for _, spec := range []LogSlice{
		{Kind: SliceHead, Count: 1, Start: 2}, {Kind: SliceHead, Count: 1, End: 2},
		{Kind: SliceTail, Count: 1, Start: 2}, {Kind: SliceTail, Count: 1, End: 2},
		{Kind: SliceRange, Start: 1, End: 2, Count: 1},
	} {
		if got, err := SliceLog(log, spec); logCode(err) != LogErrArgument {
			t.Errorf("%+v: %q, %v", spec, got, err)
		}
	}
}

func TestLogRules(t *testing.T) {
	const first = "The first line is the header; each later line is one record whose tab-separated cells follow the header columns in order. The last header cell, @log with any flags after a colon, is a marker, not a column. Header cells are path:type."
	const header = "a.b:string?~id-*=none\tready:boolean\t@log:trim,bool01"
	all := strings.Join([]string{
		first,
		"An empty cell means absent, unless its column has a default.",
		"A text cell that starts with a double quote is a JSON string.",
		"Header a.b is field b in object a.",
		"path:type? accepts null.",
		"path:string~p*s adds p before and s after each text cell, except a blank cell that takes a default.",
		"path:type=v means a blank cell is v.",
		"With trim in the marker flags, rows omit trailing empty cells, and a missing cell reads as a blank one.",
		"With bool01 in the marker flags, boolean cells are 1 for true and 0 for false.",
	}, " ")
	for text, want := range map[string]string{
		header:                              all,
		header + "\nthis\ris not canonical": all,
		"n:number\t@log":                    first + " Empty cells mean absent.",
		"n:number=0\t@log":                  first + " path:type=v means a blank cell is v.",
	} {
		for name, f := range map[string]func(string) (string, error){"RulesFor": RulesFor, "LogRulesFor": LogRulesFor} {
			if got, err := f(text); err != nil || got != want {
				t.Errorf("%s(%q): %q, %v", name, text, got, err)
			}
		}
	}
	for text, code := range map[string]LogErrorCode{
		"n:number\t@log:oops":      LogErrHeader,
		"n:number\tn:string\t@log": LogErrSchema,
	} {
		if _, err := RulesFor(text); !hasKind(err, ErrSyntax) {
			t.Errorf("RulesFor(%q): %v", text, err)
		}
		if _, err := LogRulesFor(text); logCode(err) != code {
			t.Errorf("LogRulesFor(%q): %v", text, err)
		}
	}
	if _, err := RulesFor("n:number\t@log\n\xff\n"); !hasKind(err, ErrSyntax) {
		t.Errorf("RulesFor accepted invalid UTF-8 in a log: %v", err)
	}
	if _, err := ReadLog("s:string\t@log\n\xff\n"); logCode(err) != LogErrCell {
		t.Errorf("ReadLog accepted invalid UTF-8: %v", err)
	}
}

type failingWriter struct{ left int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.left--; w.left < 0 {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

func TestEncodeRowsStreamErrors(t *testing.T) {
	columns := []LogColumn{{Path: "n", Type: ColumnNumber}}
	records, _ := mustParse(t, `[{"n":1},{"n":"bad"},{"n":2}]`).ArrayVal()
	var out bytes.Buffer
	if err := EncodeRowsStream(columns, records, nil, &out); logCode(err) != LogErrRecord {
		t.Errorf("bad record: %v", err)
	}
	if out.String() != "n:number\t@log\n1\n" {
		t.Errorf("wrote %q before the error", out.String())
	}
	if err := EncodeRowsStream(nil, records, nil, &out); logCode(err) != LogErrSchema {
		t.Errorf("no columns: %v", err)
	}
	if err := EncodeRowsStream(columns, records, nil, &failingWriter{left: 1}); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("writer error lost: %v", err)
	}
}

func TestAppendLogLeavesRecordsAlone(t *testing.T) {
	log, err := CreateLog([]LogColumn{{Path: "a.b", Type: ColumnString}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Value{
		Null(), Array(), object("x", String("1")), object("a", object()),
		object("a", String("1")), object("a", object("b", String("\xff"))),
	} {
		if _, err := AppendLog(log, []Value{bad}); logCode(err) != LogErrRecord {
			t.Errorf("%v: %v", bad, err)
		}
	}
	if got, err := AppendLog(log, nil); err != nil || got != log {
		t.Errorf("no records: %q, %v", got, err)
	}
}
