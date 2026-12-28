package terset

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// fixtureColumns reads columns from a fixture. It reports false for a shape the
// Go types cannot hold, such as null in place of a column.
func fixtureColumns(t testing.TB, v Value) ([]WriteColumn, bool) {
	t.Helper()
	items, ok := v.ArrayVal()
	if !ok {
		return nil, false
	}
	columns := make([]WriteColumn, len(items))
	for i, item := range items {
		o, ok := item.ObjectVal()
		if !ok {
			return nil, false
		}
		c := &columns[i]
		for _, m := range o.Entries() {
			switch m.Key {
			case "path":
				c.Path, ok = m.Value.StringVal()
			case "type":
				var s string
				s, ok = m.Value.StringVal()
				c.Type = WriteColumnType(s)
			case "nullable":
				c.Nullable, ok = m.Value.BoolVal()
			case "prefix":
				c.Prefix, ok = m.Value.StringVal()
			case "suffix":
				c.Suffix, ok = m.Value.StringVal()
			case "default":
				v := m.Value
				c.Default = &v
			default:
				ok = false
			}
			if !ok {
				return nil, false
			}
		}
	}
	return columns, true
}

func recordValues(records []*Object) Value {
	values := make([]Value, len(records))
	for i, r := range records {
		values[i] = ObjectValue(r)
	}
	return Array(values...)
}

func scanRows(r io.Reader, columns []WriteColumn, opts *WriteOptions) ([]*Object, error) {
	s, err := NewRowScanner(r, columns, opts)
	if err != nil {
		return nil, err
	}
	var rows []*Object
	for s.Next() {
		rows = append(rows, s.Row())
	}
	return rows, s.Err()
}

// scanEveryWay reads the text whole, one byte at a time and with the last data
// returned together with io.EOF. All three must agree.
func scanEveryWay(t testing.TB, text string, columns []WriteColumn, opts *WriteOptions) ([]*Object, error) {
	t.Helper()
	rows, err := scanRows(strings.NewReader(text), columns, opts)
	for _, r := range []io.Reader{
		iotest.OneByteReader(strings.NewReader(text)),
		iotest.DataErrReader(strings.NewReader(text)),
	} {
		again, err2 := scanRows(r, columns, opts)
		if (err == nil) != (err2 == nil) || !recordValues(rows).Equal(recordValues(again)) {
			t.Errorf("chunking changed the result of %.80q: %v, %v", text, err, err2)
		}
	}
	return rows, err
}

func TestWriteProfileCases(t *testing.T) {
	dir := filepath.Join(conformanceDir(t), "write-profile")
	for _, c := range loadCases(t, dir, "cases.json") {
		t.Run(c.str("name"), func(t *testing.T) {
			c.t = t
			columns, ok := fixtureColumns(t, c.need("columns"))
			if !ok {
				t.Fatal("bad fixture columns")
			}
			prompt, err := WritePrompt(columns, nil)
			if err != nil || !strings.Contains(prompt, "END_ROWS") {
				t.Fatalf("prompt %q, %v", prompt, err)
			}
			got, err := ReadRows(c.str("text"), columns, nil)
			if err != nil || !recordValues(got).Equal(c.need("records")) {
				t.Errorf("ReadRows: %s, %v", mustJSON(t, recordValues(got)), err)
			}
			got, err = scanEveryWay(t, c.str("text"), columns, nil)
			if err != nil || !recordValues(got).Equal(c.need("records")) {
				t.Errorf("RowScanner: %s, %v", mustJSON(t, recordValues(got)), err)
			}
		})
	}
}

func TestWriteProfileRejections(t *testing.T) {
	dir := filepath.Join(conformanceDir(t), "write-profile")
	var untyped []string
	for _, c := range loadCases(t, dir, "rejections.json") {
		name := c.str("name")
		columns, ok := fixtureColumns(t, c.need("columns"))
		if !ok {
			untyped = append(untyped, name)
			continue
		}
		want := ErrWriteProfile
		if _, invalid := c.get("invalidColumns"); invalid {
			want = ErrInvalidColumn
			if _, err := WritePrompt(columns, nil); !hasKind(err, want) {
				t.Errorf("%s: WritePrompt gave %v", name, err)
			}
		}
		if _, err := ReadRows(c.str("text"), columns, nil); !hasKind(err, want) {
			t.Errorf("%s: ReadRows gave %v", name, err)
		}
		if _, err := scanEveryWay(t, c.str("text"), columns, nil); !hasKind(err, want) {
			t.Errorf("%s: RowScanner gave %v", name, err)
		}
	}
	// A null column cannot be written with the Go types.
	if got := strings.Join(untyped, ","); got != "invalid column entry" {
		t.Errorf("fixtures the Go types cannot hold: %s", got)
	}
}

func TestBooleanPrompts(t *testing.T) {
	templates := fixture{t, loadJSON(t, conformanceDir(t), "write-profile", "boolean-prompts.json")}
	no := Bool(false)
	columns := []WriteColumn{{Path: "active", Type: ColumnBoolean, Default: &no}}
	for _, compact := range []bool{false, true} {
		for _, short := range []bool{false, true} {
			o := &WriteOptions{Compact: compact, ShortBooleans: BoolPtr(short)}
			name := fmt.Sprintf("compact=%v short=%v", compact, short)
			key, end, word := "full", "END_ROWS", "true or false"
			if compact {
				key, end = "compact", "---"
			}
			if short {
				word = "1/0"
			}
			want := strings.ReplaceAll(templates.str(key), "{boolean}", word)
			if got, err := WritePrompt(columns, o); err != nil || got != want {
				t.Errorf("%s: %v\n got %q\nwant %q", name, err, got, want)
			}
			if short == compact { // the default of this mode
				if got, err := WritePrompt(columns, &WriteOptions{Compact: compact}); err != nil || got != want {
					t.Errorf("%s: nil ShortBooleans gave %q, %v", name, got, err)
				}
			}
			for literal, value := range map[string]bool{"true": true, "false": false, "1": true, "0": false} {
				records := Array(object("active", Bool(value)))
				for reader, read := range map[string]func() ([]*Object, error){
					"ReadRows":   func() ([]*Object, error) { return ReadRows(literal+"\n"+end, columns, o) },
					"RowScanner": func() ([]*Object, error) { return scanEveryWay(t, literal+"\n"+end, columns, o) },
				} {
					rows, err := read()
					if !short && len(literal) == 1 {
						if !hasKind(err, ErrWriteProfile) {
							t.Errorf("%s: %s accepted %s: %v", name, reader, literal, err)
						}
					} else if err != nil || !recordValues(rows).Equal(records) {
						t.Errorf("%s: %s(%s) gave %v, %v", name, reader, literal, recordValues(rows), err)
					}
				}
			}
		}
	}
}

func TestTrailingTabOption(t *testing.T) {
	columns := []WriteColumn{{Path: "a", Type: ColumnNumber}, {Path: "b", Type: ColumnNumber}}
	for _, compact := range []bool{false, true} {
		for _, trim := range []*bool{nil, BoolPtr(false), BoolPtr(true)} {
			o := &WriteOptions{Compact: compact, TrimTrailingTabs: trim}
			want, end := compact, "END_ROWS"
			if trim != nil {
				want = *trim
			}
			if compact {
				end = "---"
			}
			prompt, err := WritePrompt(columns, o)
			if err != nil || strings.Contains(strings.ToLower(prompt), "omit trailing tabs") != want {
				t.Errorf("compact=%v trim=%v: %q, %v", compact, want, prompt, err)
			}
			if _, err := ReadRows("1\n"+end, columns, o); (err == nil) != want {
				t.Errorf("compact=%v trim=%v: short row gave %v", compact, want, err)
			}
			if _, err := ReadRows("1\t\n"+end, columns, o); err != nil {
				t.Errorf("compact=%v trim=%v: full row gave %v", compact, want, err)
			}
		}
	}
}

func TestCompactWriteProfile(t *testing.T) {
	open := String("open")
	columns := []WriteColumn{
		{Path: "id", Type: ColumnString, Prefix: "ORD-"},
		{Path: "status", Type: ColumnString, Default: &open},
		{Path: "active", Type: ColumnBoolean},
		{Path: "note", Type: ColumnString, Nullable: true},
	}
	opts := &WriteOptions{Compact: true}
	prompt, err := WritePrompt(columns, opts)
	want := "Output TSV rows (no header), then ---. Fields: id (str; omit ORD-*), status (str; blank=open), " +
		"active (1/0), note (str; nullable). Blank=absent (or default), \"\"=empty text, " +
		"JSON-quote tabs/newlines/quotes. Omit trailing tabs.\nid\tstatus\tactive\tnote"
	if err != nil || prompt != want {
		t.Errorf("prompt:\n got %q, %v\nwant %q", prompt, err, want)
	}
	records := mustParse(t, `[{"id":"ORD-100","status":"open","active":true,"note":null},
		{"id":"ORD-101","status":"closed","active":false}]`)
	for _, end := range []string{"---", "---\n", "---\n\n"} {
		answer := "100\t\t1\tnull\n101\tclosed\t0\n" + end
		rows, err := ReadRows(answer, columns, opts)
		if err != nil || !recordValues(rows).Equal(records) {
			t.Errorf("ReadRows: %s, %v", mustJSON(t, recordValues(rows)), err)
		}
		rows, err = scanEveryWay(t, answer, columns, opts)
		if err != nil || !recordValues(rows).Equal(records) {
			t.Errorf("RowScanner: %s, %v", mustJSON(t, recordValues(rows)), err)
		}
	}
}

func TestInvalidColumnSettings(t *testing.T) {
	text, negZero, lone := String("5"), mustParse(t, "-0"), String("\xed\xa0\x80")
	for name, c := range map[string]WriteColumn{
		"no type":                {Path: "a"},
		"default of wrong type":  {Path: "a", Type: ColumnNumber, Default: &text},
		"negative zero default":  {Path: "a", Type: ColumnNumber, Default: &negZero},
		"surrogate in default":   {Path: "a", Type: ColumnString, Default: &lone},
		"prefix on a number":     {Path: "a", Type: ColumnNumber, Prefix: "#"},
		"invalid UTF-8 in affix": {Path: "a", Type: ColumnString, Suffix: "\xff"},
		"invalid UTF-8 in path":  {Path: "\xff", Type: ColumnString},
	} {
		if _, err := WritePrompt([]WriteColumn{c}, nil); !hasKind(err, ErrInvalidColumn) {
			t.Errorf("%s: WritePrompt gave %v", name, err)
		}
		if _, err := NewRowScanner(strings.NewReader(""), []WriteColumn{c}, nil); !hasKind(err, ErrInvalidColumn) {
			t.Errorf("%s: NewRowScanner gave %v", name, err)
		}
	}
}

var labelColumn = []WriteColumn{{Path: "label", Type: ColumnString}}

func TestRowScannerLongRow(t *testing.T) {
	long := strings.Repeat("0123456789abcdé", 20000) // over 300 kB
	text := long + "\r\nshort\r\nEND_ROWS\r\n"
	want := Array(object("label", String(long)), object("label", String("short")))
	rows, err := scanEveryWay(t, text, labelColumn, nil)
	if err != nil || !recordValues(rows).Equal(want) {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
}

func TestRowScannerEndings(t *testing.T) {
	for _, c := range []struct {
		name, text, message string
		rows                int
	}{
		{"no final line feed", "a\nEND_ROWS", "", 1},
		{"CRLF", "a\r\nb\r\nEND_ROWS\r\n\r\n", "", 2},
		{"fence", "```tsv\na\nEND_ROWS\n```\n\n", "", 1},
		{"bare CR in a row", "a\rb\nEND_ROWS\n", "Expected LF or CRLF line endings.", 0},
		{"two CRs", "a\r\r\nEND_ROWS\n", "Expected LF or CRLF line endings.", 0},
		{"CR at the end", "a\nEND_ROWS\r", "Expected LF or CRLF line endings.", 1},
		{"CR after the end line", "a\nEND_ROWS\n\r", "Expected LF or CRLF line endings.", 1},
		{"cut off in a row", "a\nb", "Missing END_ROWS end line.", 2},
		{"cut off after a row", "a\n", "Missing END_ROWS end line.", 1},
		{"cut off in the end line", "a\nEND_RO", "Missing END_ROWS end line.", 2},
		{"empty", "", "Missing END_ROWS end line.", 0},
		{"fence left open", "```\na\nEND_ROWS\n", "Missing closing code fence.", 1},
		{"text after the end line", "a\nEND_ROWS\nDone!\n", "Unexpected content after END_ROWS.", 1},
		{"text after a blank line", "a\nEND_ROWS\n\nb", "Unexpected content after END_ROWS.", 1},
		{"second end line", "a\nEND_ROWS\nEND_ROWS\n", "Unexpected content after END_ROWS.", 1},
		{"text after the fence", "```\na\nEND_ROWS\n```\nb\n", "Unexpected content after the closing code fence.", 1},
		{"invalid UTF-8", "a\n\xff\nEND_ROWS\n", "The answer must be valid UTF-8.", 1},
		{"surrogate bytes", "\xed\xa0\x80\nEND_ROWS\n", "The answer must be valid UTF-8.", 0},
	} {
		rows, err := scanEveryWay(t, c.text, labelColumn, nil)
		message := ""
		if err != nil {
			var typed *Error
			if !errors.As(err, &typed) || typed.Kind != ErrWriteProfile {
				t.Errorf("%s: error %v", c.name, err)
				continue
			}
			message = typed.Message
		}
		if len(rows) != c.rows || message != c.message {
			t.Errorf("%s: %d rows, %q", c.name, len(rows), message)
		}
		if _, err := ReadRows(c.text, labelColumn, nil); (err == nil) != (c.message == "") {
			t.Errorf("%s: ReadRows gave %v", c.name, err)
		}
	}
}

func TestRowScannerYieldsBeforeTheEnd(t *testing.T) {
	r, w := io.Pipe()
	go func() {
		_, _ = io.WriteString(w, "pear\n")
		// The write above returns only once the scanner has read the row.
		w.CloseWithError(io.ErrUnexpectedEOF)
	}()
	s, err := NewRowScanner(r, labelColumn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Next() || s.Err() != nil {
		t.Fatalf("no provisional row: %v", s.Err())
	}
	if v, _ := s.Row().Get("label"); !v.Equal(String("pear")) {
		t.Errorf("row %v", v)
	}
	if s.Next() || s.Row() != nil || !errors.Is(s.Err(), io.ErrUnexpectedEOF) {
		t.Errorf("reader error lost: %v", s.Err())
	}
	if s.Next() {
		t.Error("Next returned true after an error")
	}
}
