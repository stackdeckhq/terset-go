package terset

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	endLine        = "END_ROWS"
	compactEndLine = "---"
)

// WriteColumnType is the type of a column a model writes.
type WriteColumnType string

const (
	// ColumnString holds text.
	ColumnString WriteColumnType = "string"
	// ColumnNumber holds a finite binary64 number.
	ColumnNumber WriteColumnType = "number"
	// ColumnBoolean holds true or false.
	ColumnBoolean WriteColumnType = "boolean"
)

// WriteColumn describes one column that a model writes.
type WriteColumn struct {
	// Path is a field name, or two joined with a dot such as address.city.
	Path string
	Type WriteColumnType
	// Default is the value of a blank cell. A nil Default leaves the field out.
	Default *Value
	// Prefix and Suffix are added to each cell of a string column.
	Prefix string
	Suffix string
	// Nullable accepts null as a cell.
	Nullable bool
}

// WriteOptions changes the prompt and what the reader accepts. A nil pointer
// means Write Profile v1.
type WriteOptions struct {
	// Compact selects Write Profile v2: a shorter prompt and the --- end line.
	// It turns on both options below unless they are set.
	Compact bool
	// ShortBooleans asks for 1 and 0. The reader still accepts true and false.
	// Nil means the value of Compact. Set it with BoolPtr.
	ShortBooleans *bool
	// TrimTrailingTabs lets a row leave out blank cells at its end. Nil means the
	// value of Compact. Set it with BoolPtr.
	TrimTrailingTabs *bool
}

// BoolPtr returns a pointer to v, for the optional fields of WriteOptions.
func BoolPtr(v bool) *bool { return &v }

type rowOptions struct {
	compact       bool
	trim          bool
	shortBooleans bool
	endLine       string
}

func (o *WriteOptions) resolve() rowOptions {
	r := rowOptions{endLine: endLine}
	if o != nil {
		r.compact = o.Compact
		r.trim, r.shortBooleans = o.Compact, o.Compact
		if o.TrimTrailingTabs != nil {
			r.trim = *o.TrimTrailingTabs
		}
		if o.ShortBooleans != nil {
			r.shortBooleans = *o.ShortBooleans
		}
	}
	if r.compact {
		r.endLine = compactEndLine
	}
	return r
}

type rowColumn struct {
	WriteColumn
	segments []string
}

func columnErrorf(format string, args ...any) error {
	return columnError(fmt.Sprintf(format, args...))
}

func readColumns(columns []WriteColumn) ([]rowColumn, error) {
	if len(columns) == 0 {
		return nil, columnError("Expected at least one write-profile column.")
	}
	paths, parents := map[string]bool{}, map[string]bool{}
	out := make([]rowColumn, 0, len(columns))
	for _, c := range columns {
		segments := strings.Split(c.Path, ".")
		if len(segments) > 2 || !allSimpleSegments(segments) {
			if !validWTF8(c.Path) {
				return nil, columnError("Invalid column path.")
			}
			return nil, columnErrorf("Invalid column path %s.", quoteJSON(c.Path))
		}
		if paths[c.Path] {
			return nil, columnErrorf("Duplicate column path %s.", c.Path)
		}
		root, nested := segments[0], len(segments) == 2
		if nested && paths[root] || !nested && parents[root] {
			return nil, columnErrorf("Column %s cannot be both a field and an object.", root)
		}
		if c.Type != ColumnString && c.Type != ColumnNumber && c.Type != ColumnBoolean {
			return nil, columnErrorf("Invalid type for column %s.", c.Path)
		}
		if c.Default != nil && !validDefault(c.Type, c.Default) {
			return nil, columnErrorf("Invalid default for column %s.", c.Path)
		}
		if c.Prefix != "" || c.Suffix != "" {
			if c.Type != ColumnString {
				return nil, columnErrorf("Prefix/suffix only allowed on string column %s.", c.Path)
			}
			if !utf8.ValidString(c.Prefix) || !utf8.ValidString(c.Suffix) {
				return nil, columnErrorf("Prefix/suffix of column %s must be valid UTF-8.", c.Path)
			}
		}
		paths[c.Path] = true
		if nested {
			parents[root] = true
		}
		out = append(out, rowColumn{c, segments})
	}
	return out, nil
}

func validDefault(kind WriteColumnType, v *Value) bool {
	switch kind {
	case ColumnString:
		return v.kind == KindString && utf8.ValidString(v.s)
	case ColumnNumber:
		return v.kind == KindNumber && checkValue(v, 0, ErrInvalidColumn, true) == nil
	}
	return v.kind == KindBool
}

func (c *rowColumn) spec(o rowOptions) string {
	var word string
	switch {
	case c.Type == ColumnBoolean && o.shortBooleans:
		word = "1/0"
	case c.Type == ColumnBoolean:
		word = "true or false"
	case c.Type == ColumnString && o.compact:
		word = "str"
	case c.Type == ColumnString:
		word = "text"
	case o.compact:
		word = "num"
	default:
		word = "number"
	}
	var extras []string
	if c.Prefix != "" || c.Suffix != "" {
		extras = append(extras, "omit "+c.Prefix+"*"+c.Suffix)
	}
	if c.Default != nil {
		text := c.Default.s
		if c.Default.kind != KindString {
			text = stringifyJSON(c.Default)
		}
		extras = append(extras, "blank="+text)
	}
	if c.Nullable {
		extras = append(extras, "nullable")
	}
	if len(extras) > 0 {
		word += "; " + strings.Join(extras, ", ")
	}
	return c.Path + " (" + word + ")"
}

func columnHeader(columns []rowColumn) string {
	paths := make([]string, len(columns))
	for i := range columns {
		paths[i] = columns[i].Path
	}
	return strings.Join(paths, "\t")
}

// WritePrompt returns instructions and a header that ask a model to answer in
// rows. Read the answer with ReadRows or a RowScanner and the same arguments.
func WritePrompt(columns []WriteColumn, opts *WriteOptions) (string, error) {
	schema, err := readColumns(columns)
	if err != nil {
		return "", err
	}
	return writePrompt(schema, opts.resolve()), nil
}

func writePrompt(schema []rowColumn, o rowOptions) string {
	specs := make([]string, len(schema))
	extras := false
	for i := range schema {
		c := &schema[i]
		specs[i] = c.spec(o)
		extras = extras || c.Default != nil || c.Prefix != "" || c.Suffix != "" || c.Nullable
	}
	fields := strings.Join(specs, ", ")
	oneText := len(schema) == 1 && schema[0].Type == ColumnString
	reserved, trailing := "", ""
	if o.compact {
		if oneText {
			reserved = ` Quote "` + o.endLine + `" or fence lines.`
		}
		trailing = "Keep trailing tabs."
		if o.trim {
			trailing = "Omit trailing tabs."
		}
		return "Output TSV rows (no header), then " + o.endLine + ". Fields: " + fields +
			`. Blank=absent (or default), ""=empty text, JSON-quote tabs/newlines/quotes. ` +
			trailing + reserved + "\n" + columnHeader(schema)
	}
	if oneText {
		reserved = " Quote a one-column text value if it is " + o.endLine + " or a fence line like ``` or ```tsv."
	}
	trailing = "keep trailing tabs"
	if o.trim {
		trailing = "omit trailing tabs"
	}
	blank := "Leave absent cells blank"
	if extras {
		blank = "Leave absent or default cells blank"
	}
	return "Write the records in the order given. The fields in order are " + fields +
		". A dotted name is a field inside an object.\n\n" +
		"Write one tab-separated row per record using the columns below, without repeating the header, then write " +
		o.endLine + " on its own line. " + blank + ", " + trailing + `, and write "" for empty text. ` +
		"Write text that contains a tab, a line break or a double quote as a JSON string." + reserved +
		" Return only the answer.\n" + columnHeader(schema)
}

func isFenceLine(line string) bool {
	rest, ok := strings.CutPrefix(line, "```")
	if !ok {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if c := rest[i]; !isDigit(c) && !isLetter(c) && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// readJSONNumber reads a cell that is exactly one JSON number. A zero must be
// written as zero: -0 and numbers that underflow to zero are rejected.
func readJSONNumber(cell string) (float64, bool) {
	p := &jsonParser{s: cell}
	token, err := p.scanNumber()
	if err != nil || token != cell {
		return 0, false
	}
	n, err := strconv.ParseFloat(cell, 64)
	if math.IsInf(n, 0) || err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	if n == 0 {
		mantissa := cell
		if i := strings.IndexAny(cell, "eE"); i >= 0 {
			mantissa = cell[:i]
		}
		if strings.Trim(mantissa, "0.") != "" {
			return 0, false
		}
	}
	return n, true
}

func writeErrorf(format string, args ...any) error {
	return writeError(fmt.Sprintf(format, args...))
}

func (c *rowColumn) read(cell string, row int, o rowOptions) (Value, error) {
	if c.Nullable && cell == "null" {
		return Null(), nil
	}
	fail := func(problem string) (Value, error) {
		return Value{}, writeErrorf("Row %d column %s must be %s.", row, c.Path, problem)
	}
	switch c.Type {
	case ColumnString:
		text := cell
		if cell[0] == '"' {
			var err error
			if text, err = parseJSONString(cell, true); err != nil {
				return fail("a valid JSON string when it starts with a double quote")
			}
		}
		return String(c.Prefix + text + c.Suffix), nil
	case ColumnBoolean:
		switch {
		case cell == "true", o.shortBooleans && cell == "1":
			return Bool(true), nil
		case cell == "false", o.shortBooleans && cell == "0":
			return Bool(false), nil
		case o.shortBooleans:
			return fail("1, 0, true or false")
		}
		return fail("true or false")
	}
	n, ok := readJSONNumber(cell)
	if !ok {
		return fail("a finite JSON number")
	}
	return Number(n), nil
}

func parseRow(line string, row int, schema []rowColumn, o rowOptions) (*Object, error) {
	if isFenceLine(line) {
		return nil, writeErrorf("Unexpected code fence on row %d.", row)
	}
	var cells []string
	if line != "" || !o.trim {
		cells = strings.Split(line, "\t")
	}
	if o.trim && len(cells) > len(schema) {
		return nil, writeErrorf("Row %d has %d cells, expected at most %d.", row, len(cells), len(schema))
	}
	if !o.trim && len(cells) != len(schema) {
		return nil, writeErrorf("Row %d has %d cells, expected %d.", row, len(cells), len(schema))
	}
	record := NewObject()
	for i := range schema {
		c := &schema[i]
		var val Value
		if i < len(cells) && cells[i] != "" {
			var err error
			if val, err = c.read(cells[i], row, o); err != nil {
				return nil, err
			}
		} else if c.Default != nil {
			val = *c.Default
		} else {
			continue
		}
		if err := setPath(record, c.segments, val); err != nil {
			return nil, err
		}
	}
	return record, nil
}

func trimEmptyLines(lines []string) []string {
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func indexLine(lines []string, line string) int {
	for i := range lines {
		if lines[i] == line {
			return i
		}
	}
	return -1
}

const (
	badLineEnding    = "Expected LF or CRLF line endings."
	badUTF8          = "The answer must be valid UTF-8."
	missingFence     = "Missing closing code fence."
	contentPastFence = "Unexpected content after the closing code fence."
)

// ReadRows reads a complete answer to WritePrompt. It rejects an answer that is
// cut off, has extra text or does not match the columns.
func ReadRows(text string, columns []WriteColumn, opts *WriteOptions) ([]*Object, error) {
	schema, err := readColumns(columns)
	if err != nil {
		return nil, err
	}
	return readRows(text, schema, opts.resolve())
}

func readRows(text string, schema []rowColumn, o rowOptions) ([]*Object, error) {
	if !utf8.ValidString(text) {
		return nil, writeError(badUTF8)
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.IndexByte(text, '\r') >= 0 {
		return nil, writeError(badLineEnding)
	}
	lines := trimEmptyLines(strings.Split(text, "\n"))
	if len(lines) > 0 && isFenceLine(lines[0]) {
		lines = lines[1:]
		closing := indexLine(lines, "```")
		if closing < 0 {
			return nil, writeError(missingFence)
		}
		if closing != len(lines)-1 {
			return nil, writeError(contentPastFence)
		}
		lines = trimEmptyLines(lines[:closing])
	}
	end := indexLine(lines, o.endLine)
	if end < 0 {
		return nil, writeErrorf("Missing %s end line.", o.endLine)
	}
	if end != len(lines)-1 {
		return nil, writeErrorf("Unexpected content after %s.", o.endLine)
	}
	records := make([]*Object, end)
	for i, line := range lines[:end] {
		var err error
		if records[i], err = parseRow(line, i+1, schema, o); err != nil {
			return nil, err
		}
	}
	return records, nil
}

// RowScanner reads an answer to WritePrompt while it streams in.
//
// Rows are provisional until Next returns false and Err returns nil. A later
// line can still show that the answer was cut off or invalid.
type RowScanner struct {
	reader  *bufio.Reader
	schema  []rowColumn
	opts    rowOptions
	row     *Object
	err     error
	rows    int
	started bool
	fenced  bool
	ended   bool // saw the end line
	closed  bool // saw the closing fence
	eof     bool
}

// NewRowScanner returns a scanner over r. Lines can be of any length.
func NewRowScanner(r io.Reader, columns []WriteColumn, opts *WriteOptions) (*RowScanner, error) {
	schema, err := readColumns(columns)
	if err != nil {
		return nil, err
	}
	return &RowScanner{reader: bufio.NewReader(r), schema: schema, opts: opts.resolve()}, nil
}

// Next reads the next row. It returns false at the end or on an error.
func (s *RowScanner) Next() bool {
	s.row = nil
	for s.err == nil && !s.eof {
		line, err := s.reader.ReadString('\n')
		switch {
		case err == nil:
			line = strings.TrimSuffix(line[:len(line)-1], "\r")
		case err == io.EOF:
			s.eof = true
			if line == "" {
				continue
			}
		default:
			s.err = err
			return false
		}
		if s.row, s.err = s.line(line); s.row != nil {
			return true
		}
	}
	if s.err == nil {
		if s.fenced && !s.closed {
			s.err = writeError(missingFence)
		} else if !s.ended {
			s.err = writeErrorf("Missing %s end line.", s.opts.endLine)
		}
	}
	return false
}

// Row returns the row that the last call to Next read, or nil.
func (s *RowScanner) Row() *Object { return s.row }

// Err returns the first error. It is nil when the answer was complete.
func (s *RowScanner) Err() error { return s.err }

func (s *RowScanner) line(line string) (*Object, error) {
	if strings.IndexByte(line, '\r') >= 0 {
		return nil, writeError(badLineEnding)
	}
	if !utf8.ValidString(line) {
		return nil, writeError(badUTF8)
	}
	if !s.started {
		s.started = true
		if isFenceLine(line) {
			s.fenced = true
			return nil, nil
		}
	}
	switch {
	case s.closed:
		if line != "" {
			return nil, writeError(contentPastFence)
		}
	case s.ended:
		if s.fenced && line == "```" {
			s.closed = true
		} else if line != "" {
			return nil, writeErrorf("Unexpected content after %s.", s.opts.endLine)
		}
	case line == s.opts.endLine:
		s.ended = true
	default:
		s.rows++
		return parseRow(line, s.rows, s.schema, s.opts)
	}
	return nil, nil
}
