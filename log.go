package terset

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// LogColumn describes one log column with the fields of a WriteColumn.
type LogColumn = WriteColumn

// LogOptions sets the flags in the header of a log.
type LogOptions struct {
	// TrimTrailingTabs drops blank cells at the end of each row.
	TrimTrailingTabs bool
	// ShortBooleans writes booleans as 1 and 0.
	ShortBooleans bool
}

// Log is a decoded log.
type Log struct {
	Columns []LogColumn
	Options LogOptions
	Records []*Object
}

// LogSliceKind selects which end of a log SliceLog keeps.
type LogSliceKind string

const (
	// SliceHead keeps the first Count rows.
	SliceHead LogSliceKind = "head"
	// SliceTail keeps the last Count rows.
	SliceTail LogSliceKind = "tail"
	// SliceRange keeps the rows from Start up to but not including End.
	SliceRange LogSliceKind = "range"
)

// LogSlice selects whole rows. Counts and indexes past the end are clamped.
type LogSlice struct {
	Kind  LogSliceKind
	Count int
	Start int
	End   int
}

// LogErrorCode is a stable Log version 1 error code.
type LogErrorCode string

const (
	LogErrEmpty        LogErrorCode = "empty"
	LogErrLineEnding   LogErrorCode = "line-ending"
	LogErrUnterminated LogErrorCode = "unterminated"
	LogErrHeader       LogErrorCode = "header"
	LogErrSchema       LogErrorCode = "schema"
	LogErrWidth        LogErrorCode = "width"
	LogErrCell         LogErrorCode = "cell"
	LogErrCanonical    LogErrorCode = "canonical"
	LogErrRecord       LogErrorCode = "record"
	LogErrAnswer       LogErrorCode = "answer"
	LogErrArgument     LogErrorCode = "argument"
)

// LogError is the error type of every log function, except that
// EncodeRowsStream also returns errors from its writer.
type LogError struct {
	Code    LogErrorCode
	Message string
}

func (e *LogError) Error() string { return string(e.Code) + ": " + e.Message }

func logError(code LogErrorCode, format string, args ...any) error {
	return &LogError{code, fmt.Sprintf(format, args...)}
}

// logSchema maps each root field to its nested fields. A nil set means the
// field itself is a column.
type logSchema struct {
	columns []LogColumn
	paths   [][]string
	fields  map[string]map[string]bool
	options LogOptions
}

func validLogColumn(c *LogColumn) bool {
	segments := strings.Split(c.Path, ".")
	switch c.Type {
	case ColumnString:
		if !utf8.ValidString(c.Prefix) || !utf8.ValidString(c.Suffix) {
			return false
		}
	case ColumnNumber, ColumnBoolean:
		if c.Prefix != "" || c.Suffix != "" {
			return false
		}
	default:
		return false
	}
	return len(segments) <= 2 && allSimpleSegments(segments) &&
		(c.Default == nil || validDefault(c.Type, c.Default))
}

func prepareLog(columns []LogColumn, options LogOptions) (*logSchema, error) {
	bad := func() (*logSchema, error) {
		return nil, logError(LogErrSchema, "Expected valid, unique columns without field and parent conflicts")
	}
	if len(columns) == 0 {
		return bad()
	}
	s := &logSchema{columns: columns, fields: map[string]map[string]bool{}, options: options}
	for i := range columns {
		if !validLogColumn(&columns[i]) {
			return bad()
		}
		path := strings.Split(columns[i].Path, ".")
		children, seen := s.fields[path[0]]
		if len(path) == 1 {
			if seen {
				return bad()
			}
			s.fields[path[0]] = nil
		} else {
			if !seen {
				children = map[string]bool{}
				s.fields[path[0]] = children
			}
			if children == nil || children[path[1]] {
				return bad()
			}
			children[path[1]] = true
		}
		s.paths = append(s.paths, path)
	}
	return s, nil
}

func headerValue(text string) string {
	if safeID(text) && text[0] != '"' && !strings.ContainsAny(text, "*=") {
		return text
	}
	return quoteJSON(text)
}

func logColumnSpec(c *LogColumn) string {
	cell := c.Path + ":" + string(c.Type)
	if c.Nullable {
		cell += "?"
	}
	if c.Prefix != "" || c.Suffix != "" {
		cell += "~"
		if c.Prefix != "" {
			cell += headerValue(c.Prefix)
		}
		cell += "*"
		if c.Suffix != "" {
			cell += headerValue(c.Suffix)
		}
	}
	if c.Default != nil {
		if c.Default.kind == KindString {
			cell += "=" + headerValue(c.Default.s)
		} else {
			cell += "=" + stringifyJSON(c.Default)
		}
	}
	return cell
}

func (s *logSchema) header() string {
	var b strings.Builder
	for i := range s.columns {
		b.WriteString(logColumnSpec(&s.columns[i]))
		b.WriteByte('\t')
	}
	b.WriteString("@log")
	switch o := s.options; {
	case o.TrimTrailingTabs && o.ShortBooleans:
		b.WriteString(":trim,bool01")
	case o.TrimTrailingTabs:
		b.WriteString(":trim")
	case o.ShortBooleans:
		b.WriteString(":bool01")
	}
	b.WriteByte('\n')
	return b.String()
}

// cutHeaderValue reads a bare or quoted value. A bare value ends at stop, or at
// the end of the text when stop is 0.
func cutHeaderValue(text string, stop byte) (value, rest string, ok bool) {
	if strings.HasPrefix(text, `"`) {
		end := quotedEnd(text, 0)
		if end < 0 {
			return "", "", false
		}
		value, err := parseJSONString(text[:end], false)
		return value, text[end:], err == nil && utf8.ValidString(value)
	}
	end := len(text)
	if stop != 0 {
		if i := strings.IndexByte(text, stop); i >= 0 {
			end = i
		}
	}
	return text[:end], text[end:], true
}

func parseLogColumn(cell string) (LogColumn, error) {
	c, ok := scanLogColumn(cell)
	if !ok || !validLogColumn(&c) || logColumnSpec(&c) != cell {
		return LogColumn{}, logError(LogErrHeader, "Invalid column %q", cell)
	}
	return c, nil
}

func scanLogColumn(cell string) (c LogColumn, ok bool) {
	path, rest, ok := strings.Cut(cell, ":")
	if !ok {
		return c, false
	}
	end := strings.IndexAny(rest, "?~=")
	if end < 0 {
		end = len(rest)
	}
	c = LogColumn{Path: path, Type: WriteColumnType(rest[:end])}
	rest = rest[end:]
	if after, found := strings.CutPrefix(rest, "?"); found {
		c.Nullable, rest = true, after
	}
	if after, found := strings.CutPrefix(rest, "~"); found {
		if c.Type != ColumnString {
			return c, false
		}
		if c.Prefix, rest, ok = cutHeaderValue(after, '*'); !ok {
			return c, false
		}
		if rest, ok = strings.CutPrefix(rest, "*"); !ok {
			return c, false
		}
		if c.Suffix, rest, ok = cutHeaderValue(rest, '='); !ok {
			return c, false
		}
	}
	if after, found := strings.CutPrefix(rest, "="); found {
		var v Value
		switch c.Type {
		case ColumnString:
			var text string
			text, rest, ok = cutHeaderValue(after, 0)
			v = String(text)
		case ColumnNumber:
			var n float64
			n, ok = readJSONNumber(after)
			v, rest = Number(n), ""
		default:
			var b bool
			b, ok = readBoolean(after, false)
			v, rest = Bool(b), ""
		}
		if !ok {
			return c, false
		}
		c.Default = &v
	}
	return c, rest == ""
}

func parseLogHeader(header string) ([]LogColumn, LogOptions, error) {
	var o LogOptions
	i := strings.LastIndexByte(header, '\t')
	marker := header[i+1:]
	switch marker {
	case "@log":
	case "@log:trim":
		o.TrimTrailingTabs = true
	case "@log:bool01":
		o.ShortBooleans = true
	case "@log:trim,bool01":
		o = LogOptions{TrimTrailingTabs: true, ShortBooleans: true}
	default:
		i = -1
	}
	if i < 0 || !utf8.ValidString(header) {
		return nil, o, logError(LogErrHeader, "A log needs columns and a final @log marker")
	}
	cells := strings.Split(header[:i], "\t")
	columns := make([]LogColumn, len(cells))
	for i, cell := range cells {
		var err error
		if columns[i], err = parseLogColumn(cell); err != nil {
			return nil, o, err
		}
	}
	return columns, o, nil
}

func readBoolean(cell string, short bool) (value, ok bool) {
	switch {
	case cell == "true", short && cell == "1":
		return true, true
	case cell == "false", short && cell == "0":
		return false, true
	}
	return false, false
}

// readLogCell reports ok false for a blank cell without a default.
func readLogCell(cell string, c *LogColumn, short bool) (v Value, ok bool, err error) {
	if cell == "" {
		if c.Default == nil {
			return Value{}, false, nil
		}
		return *c.Default, true, nil
	}
	if c.Nullable && cell == "null" {
		return Null(), true, nil
	}
	switch c.Type {
	case ColumnNumber:
		var n float64
		n, ok = readJSONNumber(cell)
		v = Number(n)
	case ColumnBoolean:
		var b bool
		b, ok = readBoolean(cell, short)
		v = Bool(b)
	default:
		text := cell
		ok = utf8.ValidString(cell)
		if ok && cell[0] == '"' {
			text, err = parseJSONString(cell, true)
			ok = err == nil
		}
		v = String(c.Prefix + text + c.Suffix)
	}
	if !ok {
		return Value{}, false, logError(LogErrCell, "Invalid value in column %s", c.Path)
	}
	return v, true, nil
}

func writeLogCell(v *Value, c *LogColumn, short bool) (string, error) {
	bad := func() (string, error) {
		return "", logError(LogErrRecord, "Invalid or missing value in column %s", c.Path)
	}
	if v == nil {
		if c.Default == nil {
			return "", nil
		}
		return bad()
	}
	if v.kind == KindNull && c.Nullable {
		return "null", nil
	}
	if c.Default != nil && v.kind == c.Default.kind && checkValue(v, 0, ErrInvalidInput, true) == nil && v.Equal(*c.Default) {
		return "", nil
	}
	switch {
	case v.kind == KindNumber && c.Type == ColumnNumber && checkValue(v, 0, ErrInvalidInput, true) == nil:
		return formatNumber(v.n), nil
	case v.kind == KindBool && c.Type == ColumnBoolean:
		switch {
		case !short:
			return stringifyJSON(v), nil
		case v.b:
			return "1", nil
		}
		return "0", nil
	case v.kind == KindString && c.Type == ColumnString && validWTF8(v.s):
		text, hasPrefix := strings.CutPrefix(v.s, c.Prefix)
		text, hasSuffix := strings.CutSuffix(text, c.Suffix)
		if !hasPrefix || !hasSuffix {
			return bad()
		}
		if text != "" && text[0] != '"' && !(c.Nullable && text == "null") &&
			utf8.ValidString(text) && !hasTroubleChar(text) {
			return text, nil
		}
		return quoteJSON(text), nil
	}
	return bad()
}

func (s *logSchema) writeRow(record *Object) (string, error) {
	members := record.ordered()
	for i := range members {
		m := &members[i]
		children, known := s.fields[m.Key]
		if !known {
			return "", logError(LogErrRecord, "Field %q has no column", m.Key)
		}
		if children == nil {
			continue
		}
		ok := m.Value.kind == KindObject && m.Value.o.Len() > 0
		if ok {
			for _, child := range m.Value.o.ordered() {
				ok = ok && children[child.Key]
			}
		}
		if !ok {
			return "", logError(LogErrRecord, "Empty nested object or invalid field under %q", m.Key)
		}
	}
	cells := make([]string, len(s.columns))
	for i, path := range s.paths {
		v := record.lookup(path[0])
		if v != nil && len(path) == 2 {
			v = v.o.lookup(path[1])
		}
		var err error
		if cells[i], err = writeLogCell(v, &s.columns[i], s.options.ShortBooleans); err != nil {
			return "", err
		}
	}
	row := strings.Join(cells, "\t")
	if s.options.TrimTrailingTabs {
		row = strings.TrimRight(row, "\t")
	}
	if row == endLine || row == compactEndLine || isFenceLine(row) {
		row = quoteJSON(row)
	}
	return row, nil
}

func (s *logSchema) writeValue(record *Value) (string, error) {
	if record.kind != KindObject {
		return "", logError(LogErrRecord, "Expected a record object")
	}
	return s.writeRow(record.o)
}

func (o *LogOptions) orDefault() LogOptions {
	if o == nil {
		return LogOptions{}
	}
	return *o
}

// CreateLog returns the header line of a new log.
func CreateLog(columns []LogColumn, opts *LogOptions) (string, error) {
	schema, err := prepareLog(columns, opts.orDefault())
	if err != nil {
		return "", err
	}
	return schema.header(), nil
}

type parsedLog struct {
	schema  *logSchema
	header  string
	rows    []string
	records []*Object
}

func parseLog(text string) (*parsedLog, error) {
	if text == "" {
		return nil, logError(LogErrEmpty, "Empty log")
	}
	if strings.IndexByte(text, '\r') >= 0 {
		return nil, logError(LogErrLineEnding, "CR in a log")
	}
	body, ok := strings.CutSuffix(text, "\n")
	if !ok {
		return nil, logError(LogErrUnterminated, "A log ends with LF")
	}
	lines := strings.Split(body, "\n")
	columns, options, err := parseLogHeader(lines[0])
	if err != nil {
		return nil, err
	}
	schema, err := prepareLog(columns, options)
	if err != nil {
		return nil, err
	}
	log := &parsedLog{schema: schema, header: lines[0], rows: lines[1:]}
	for i, row := range log.rows {
		cells := strings.Split(row, "\t")
		if len(cells) > len(columns) || !options.TrimTrailingTabs && len(cells) != len(columns) {
			return nil, logError(LogErrWidth, "Wrong cell count on row %d", i+1)
		}
		record := NewObject()
		for j := range columns {
			cell := ""
			if j < len(cells) {
				cell = cells[j]
			}
			v, ok, err := readLogCell(cell, &columns[j], options.ShortBooleans)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := setPath(record, schema.paths[j], v); err != nil {
					return nil, logError(LogErrSchema, "%v", err)
				}
			}
		}
		if canonical, err := schema.writeRow(record); err != nil {
			return nil, err
		} else if canonical != row {
			return nil, logError(LogErrCanonical, "Noncanonical row %d", i+1)
		}
		log.records = append(log.records, record)
	}
	return log, nil
}

// ReadLog reads a complete log. It rejects a log that is cut off or that is not
// spelled the way AppendLog writes it.
func ReadLog(text string) (*Log, error) {
	log, err := parseLog(text)
	if err != nil {
		return nil, err
	}
	return &Log{Columns: log.schema.columns, Options: log.schema.options, Records: log.records}, nil
}

// AppendLog returns the log with one more row for each record.
func AppendLog(logText string, records []Value) (string, error) {
	log, err := parseLog(logText)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(logText)
	for i := range records {
		row, err := log.schema.writeValue(&records[i])
		if err != nil {
			return "", err
		}
		b.WriteString(row)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// AppendLogAnswer appends the rows of a model answer to WritePrompt. The answer
// must use the columns of the log and end with END_ROWS.
func AppendLogAnswer(logText string, answer string) (string, error) {
	log, err := parseLog(logText)
	if err != nil {
		return "", err
	}
	o := log.schema.options
	records, err := ReadRows(answer, log.schema.columns, &WriteOptions{
		TrimTrailingTabs: &o.TrimTrailingTabs,
		ShortBooleans:    &o.ShortBooleans,
	})
	if err != nil {
		return "", logError(LogErrAnswer, "%v", err)
	}
	var b strings.Builder
	b.WriteString(logText)
	for _, record := range records {
		row, err := log.schema.writeRow(record)
		if err != nil {
			return "", err
		}
		b.WriteString(row)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// SliceLog checks the whole log, then returns its header and the chosen rows.
func SliceLog(logText string, spec LogSlice) (string, error) {
	log, err := parseLog(logText)
	if err != nil {
		return "", err
	}
	for _, n := range []int{spec.Count, spec.Start, spec.End} {
		if n < 0 || int64(n) > maxSafeInt {
			return "", logError(LogErrArgument, "Slice indices must be safe integers")
		}
	}
	if spec.Kind == SliceRange && spec.Count != 0 ||
		(spec.Kind == SliceHead || spec.Kind == SliceTail) && (spec.Start != 0 || spec.End != 0) {
		return "", logError(LogErrArgument, "Slice has fields of another kind")
	}
	size := len(log.rows)
	var start, end int
	switch spec.Kind {
	case SliceHead:
		end = min(spec.Count, size)
	case SliceTail:
		start, end = size-min(spec.Count, size), size
	case SliceRange:
		if spec.Start > spec.End {
			return "", logError(LogErrArgument, "Invalid slice range")
		}
		start, end = min(spec.Start, size), min(spec.End, size)
	default:
		return "", logError(LogErrArgument, "Invalid slice")
	}
	var b strings.Builder
	b.WriteString(log.header)
	b.WriteByte('\n')
	for _, row := range log.rows[start:end] {
		b.WriteString(row)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// LogRulesFor returns the rules a model needs to read a log. It uses only the
// header line, so it also works before the log is complete.
func LogRulesFor(headerOrLog string) (string, error) {
	header, _, _ := strings.Cut(headerOrLog, "\n")
	columns, options, err := parseLogHeader(header)
	if err != nil {
		return "", err
	}
	if _, err := prepareLog(columns, options); err != nil {
		return "", err
	}
	defaults := 0
	var text, nested, nullable, affix bool
	for i := range columns {
		c := &columns[i]
		if c.Default != nil {
			defaults++
		}
		text = text || c.Type == ColumnString
		nested = nested || strings.Contains(c.Path, ".")
		nullable = nullable || c.Nullable
		affix = affix || c.Prefix != "" || c.Suffix != ""
	}
	rules := "The first line is the header; each later line is one record whose tab-separated cells follow the header columns in order. The last header cell, @log with any flags after a colon, is a marker, not a column. Header cells are path:type."
	for _, rule := range []struct {
		use  bool
		text string
	}{
		{defaults == 0, "Empty cells mean absent."},
		{defaults > 0 && defaults < len(columns), "An empty cell means absent, unless its column has a default."},
		{text, "A text cell that starts with a double quote is a JSON string."},
		{nested, "Header a.b is field b in object a."},
		{nullable, "path:type? accepts null."},
		{affix, "path:string~p*s adds p before and s after each text cell, except a blank cell that takes a default."},
		{defaults > 0, "path:type=v means a blank cell is v."},
		{options.TrimTrailingTabs, "With trim in the marker flags, rows omit trailing empty cells, and a missing cell reads as a blank one."},
		{options.ShortBooleans, "With bool01 in the marker flags, boolean cells are 1 for true and 0 for false."},
	} {
		if rule.use {
			rules += " " + rule.text
		}
	}
	return rules, nil
}

// FormatLogRow returns one row without its line feed.
func FormatLogRow(columns []LogColumn, record Value, opts *LogOptions) (string, error) {
	schema, err := prepareLog(columns, opts.orDefault())
	if err != nil {
		return "", err
	}
	return schema.writeValue(&record)
}

// EncodeRowsStream writes a header and then each record as one row. On an error,
// the rows before the bad record have already been written.
func EncodeRowsStream(columns []LogColumn, records []Value, opts *LogOptions, w io.Writer) error {
	schema, err := prepareLog(columns, opts.orDefault())
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, schema.header()); err != nil {
		return err
	}
	for i := range records {
		row, err := schema.writeValue(&records[i])
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, row+"\n"); err != nil {
			return err
		}
	}
	return nil
}
