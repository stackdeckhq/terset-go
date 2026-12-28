package terset

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	minPathSavings    = 256
	minChildSavings   = 256
	minCompactSavings = 32
)

// FormatVersion is a Terset wire format. Decode accepts every version.
type FormatVersion string

const (
	// Format10 writes tab-separated tables with empty cells.
	Format10 FormatVersion = "1.0"
	// Format11 adds name=value cells for sparse fields.
	Format11 FormatVersion = "1.1"
	// Format12 adds path entries such as a/b: value.
	Format12 FormatVersion = "1.2"
	// Format13 adds sparse positional columns and nested columns.
	Format13 FormatVersion = "1.3"
	// Format14 adds named break rows and labeled columns.
	Format14 FormatVersion = "1.4"
	// Format15 adds shared child tables.
	Format15 FormatVersion = "1.5"
	// Format16 adds column constants, sequences, templates and defaults.
	Format16 FormatVersion = "1.6"
	// Format17 adds inline framing, ISO packing and dictionaries. It is the
	// default.
	Format17 FormatVersion = "1.7"
)

// EncodeProfile picks a format by intent.
type EncodeProfile string

const (
	// ProfileCompact favors short text. It is the default.
	ProfileCompact EncodeProfile = "compact"
	// ProfileReadable favors plain tables without compact column headings.
	ProfileReadable EncodeProfile = "readable"
)

// EncodeOptions selects what Encode writes. The zero value is the compact
// profile. Set Format to pin a wire format, or Profile to pick by intent, but
// not both.
type EncodeOptions struct {
	Format  FormatVersion
	Profile EncodeProfile
}

// EncodedWithRules is encoded text with the rules a model needs to read it.
type EncodedWithRules struct {
	Text  string // same as EncodeWith(value, opts)
	Rules string // same as RulesFor(Text)
}

func (o EncodeOptions) resolve() (FormatVersion, error) {
	if o.Format != "" && o.Profile != "" {
		return "", inputError("Pass either format or profile, not both.")
	}
	switch o.Profile {
	case "":
	case ProfileCompact:
		return Format17, nil
	case ProfileReadable:
		return Format15, nil
	default:
		return "", inputError(`profile must be "compact" or "readable".`)
	}
	switch o.Format {
	case "":
		return Format17, nil
	case Format10, Format11, Format12, Format13, Format14, Format15, Format16, Format17:
		return o.Format, nil
	}
	return "", inputError(`format must be "1.0", "1.1", "1.2", "1.3", "1.4", "1.5", "1.6" or "1.7".`)
}

// Encode writes a JSON object or array as Terset text in the default format.
func Encode(value Value) (string, error) { return EncodeWith(value, EncodeOptions{}) }

// EncodeWith writes a JSON object or array as Terset text.
func EncodeWith(value Value, opts EncodeOptions) (string, error) {
	format, err := prepareEncode(&value, opts)
	if err != nil {
		return "", err
	}
	if format == Format17 {
		out, err := encode17(&value)
		return out.Text, err
	}
	return encodeOlder(&value, format), nil
}

// EncodeWithRules writes the text of EncodeWith and the rules of RulesFor in
// one pass.
func EncodeWithRules(value Value, opts EncodeOptions) (EncodedWithRules, error) {
	format, err := prepareEncode(&value, opts)
	if err != nil {
		return EncodedWithRules{}, err
	}
	if format == Format17 {
		return encode17(&value)
	}
	text := encodeOlder(&value, format)
	parsed, err := readDocument(text)
	if err != nil {
		return EncodedWithRules{}, err
	}
	return EncodedWithRules{Text: text, Rules: parsed.rules(false)}, nil
}

func prepareEncode(value *Value, opts EncodeOptions) (FormatVersion, error) {
	format, err := opts.resolve()
	if err != nil {
		return "", err
	}
	if err := checkValue(value, 0, ErrInvalidInput, true); err != nil {
		return "", err
	}
	if !value.isContainer() {
		return "", inputError("Terset requires a root object or array.")
	}
	return format, nil
}

// Decode reads canonical Terset text of any format. It rejects text that
// Encode would not write.
func Decode(text string) (Value, error) {
	parsed, _, err := readCanonical(text)
	if err != nil {
		return Value{}, err
	}
	return parsed.value, nil
}

// RulesFor returns the reading rules that canonical Terset text needs. It also
// accepts a Terset Log or its header line.
func RulesFor(text string) (string, error) {
	if !validUTF8(text) {
		return "", syntaxError("Terset text must be valid UTF-8.")
	}
	header, _, _ := strings.Cut(text, "\n")
	if strings.HasPrefix(header[strings.LastIndexByte(header, '\t')+1:], "@log") {
		rules, err := LogRulesFor(header)
		if err != nil {
			return "", syntaxError(err.Error())
		}
		return rules, nil
	}
	parsed, v17, err := readCanonical(text)
	if err != nil {
		return "", err
	}
	return parsed.rules(v17), nil
}

// StaticRules returns rules that cover every text these options can write, for
// a system prompt that stays the same between calls. It returns "" for invalid
// options. StaticRulesWith reports them as an error.
func StaticRules(opts EncodeOptions) string {
	rules, _ := StaticRulesWith(opts)
	return rules
}

// StaticRulesWith is StaticRules with an error for invalid options.
func StaticRulesWith(opts EncodeOptions) (string, error) {
	format, err := opts.resolve()
	if err != nil {
		return "", err
	}
	switch format {
	case Format17:
		return staticCompactRules(true), nil
	case Format16:
		return staticCompactRules(false), nil
	case Format15:
		return RULES + " " + (featChild | featChildTag).rules(), nil
	}
	return RULES, nil
}

func listTable(value *Value, format legacyFormat, jsonBytes int, compact bool, stats *compactStats) *tableText {
	if value.kind != KindArray {
		return nil
	}
	rows := make([]*Object, len(value.a))
	for i := range value.a {
		if value.a[i].kind != KindObject {
			return nil
		}
		rows[i] = value.a[i].o
	}
	body := encodeTable(rows, tableOptions{format: format, maxBytes: jsonBytes,
		writeCell: encodeCell, compact: compact, stats: stats})
	if body == nil || body.bytes >= jsonBytes {
		return nil
	}
	return body
}

// entryForm writes one named entry as a table, a keyed table or one line.
func entryForm(name string, value *Value, json string, format legacyFormat, compact bool, stats *compactStats) tableText {
	if body := listTable(value, format, len(json), compact, stats); body != nil {
		prefix := name + "[" + strconv.Itoa(len(value.a)) + "]:\n"
		return tableText{len(prefix) + body.bytes, prefix + body.text}
	}
	cell := json
	if value.kind == KindString && isBare(value.s) {
		cell = value.s
	}
	line := name + ": " + cell
	fallback := tableText{len(line), line}

	keys, rows := keyedRows(value)
	if rows == nil {
		return fallback
	}
	for _, key := range keys {
		if !safeID(key) || isEntryLookalike(key) {
			return fallback
		}
	}
	body := encodeTable(rows, tableOptions{format: format, entryKeys: keys, maxBytes: fallback.bytes,
		writeCell: encodeCell, compact: compact, stats: stats})
	if body == nil {
		return fallback
	}
	prefix := name + "{" + strconv.Itoa(len(keys)) + "}:\n"
	if size := len(prefix) + body.bytes; size < fallback.bytes {
		return tableText{size, prefix + body.text}
	}
	return fallback
}

type entryPlan struct {
	json  string
	base  tableText // one entry
	entry tableText // the shorter of one entry and path entries
}

func planEntry(name string, value *Value, remaining int, format legacyFormat, compact bool, stats *compactStats) entryPlan {
	var plan entryPlan
	var paths *tableText
	if remaining > 0 && value.kind == KindObject && value.o.Len() > 0 {
		var fields, texts []string
		paths = &tableText{bytes: value.o.Len() - 1}
		for _, m := range value.o.ordered() {
			child := planEntry(name+"/"+keyText(m.Key), &m.Value, remaining-1, format, compact, stats)
			fields = append(fields, quoteJSON(m.Key)+":"+child.json)
			paths.bytes += child.entry.bytes
			texts = append(texts, child.entry.text)
		}
		plan.json = "{" + strings.Join(fields, ",") + "}"
		paths.text = strings.Join(texts, "\n")
	} else {
		plan.json = stringifyJSON(value)
	}
	plan.base = entryForm(name, value, plan.json, format, compact, stats)
	plan.entry = plan.base
	if paths != nil && paths.bytes < plan.base.bytes {
		plan.entry = *paths
	}
	return plan
}

func encodeLegacy(value *Value, format legacyFormat, compact bool, stats *compactStats) string {
	if value.kind == KindArray {
		json := stringifyJSON(value)
		if body := listTable(value, format, len(json), compact, stats); body != nil {
			return "[" + strconv.Itoa(len(value.a)) + "]\n" + body.text
		}
		return json
	}
	if value.o.Len() == 0 {
		return "{}"
	}
	members := value.o.ordered()
	lines := make([]string, len(members))
	if format <= legacy11 {
		for i := range members {
			v := &members[i].Value
			lines[i] = entryForm(keyText(members[i].Key), v, stringifyJSON(v), format, false, nil).text
		}
		return strings.Join(lines, "\n")
	}
	plans := make([]entryPlan, len(members))
	savings := 0
	for i := range members {
		plans[i] = planEntry(keyText(members[i].Key), &members[i].Value, maxEntrySegments-1, format, compact, stats)
		savings += plans[i].base.bytes - plans[i].entry.bytes
	}
	for i := range plans {
		lines[i] = plans[i].base.text
		if savings >= minPathSavings {
			lines[i] = plans[i].entry.text
		}
	}
	return strings.Join(lines, "\n")
}

// encodeOlder writes a format before 1.7.
func encodeOlder(value *Value, format FormatVersion) string {
	switch format {
	case Format10:
		return encodeLegacy(value, legacy10, false, nil)
	case Format11:
		return encodeLegacy(value, legacy11, false, nil)
	case Format12:
		return encodeLegacy(value, legacy12, false, nil)
	case Format13:
		return encodeLegacy(value, legacy13, false, nil)
	case Format14:
		return encodeLegacy(value, legacy14, false, nil)
	case Format15:
		return encodeChild15(value)
	}
	return encodeCompact(value, profileV16)
}

func encodeChild15(value *Value) string {
	base := encodeLegacy(value, legacy14, false, nil)
	child := childTableCandidate(value, base, childProfile{profile: profileV16, writeCell: encodeCell})
	if len(base)-len(child) >= minChildSavings {
		return child
	}
	return base
}

func encodeCompact(value *Value, profile compactProfile) string {
	stats := &compactStats{profile: profile}
	compact := encodeLegacy(value, legacy14, true, stats)
	child := childTableCandidate(value, compact, childProfile{compact: true, profile: profile, writeCell: encodeCell})
	usedChild := len(compact)-len(child) >= minChildSavings
	if usedChild {
		compact = child
	} else if !stats.used || stats.saved >= minCompactSavings*2 {
		return compact
	}
	if legacy := encodeChild15(value); len(legacy)-len(compact) < minCompactSavings {
		return legacy
	}
	return compact
}

// parsedDocument is a decoded document and the syntax its text used.
type parsedDocument struct {
	value    Value
	features ruleFeatures
	paths    bool
	children bool
	compact  bool
}

// headerNode is a segment of the header paths. A leaf is a column.
type headerNode struct {
	leaf     bool
	children map[string]*headerNode
}

func (n *headerNode) insert(path []string) error {
	for i, segment := range path {
		next := n.children[segment]
		last := i == len(path)-1
		if next != nil && (last || next.leaf) {
			return syntaxError("Duplicate or conflicting header.")
		}
		if next == nil {
			next = &headerNode{leaf: last}
			if n.children == nil {
				n.children = map[string]*headerNode{}
			}
			n.children[segment] = next
		}
		n = next
	}
	return nil
}

func modifierFeatures(m *columnModifier) ruleFeatures {
	switch m.kind {
	case modConst:
		return featConstCol
	case modSeqInt, modSeqStr, modSeqISO:
		return featSeqCol
	case modDefault:
		return featDefaultCol
	case modISO:
		return featISO
	case modTemplate:
		f := featTemplateCol | featTemplateOne
		if m.mid != "" {
			f = featTemplateCol | featTemplateMid
		}
		if m.defaultRaw != "" {
			f |= featDefaultCol
		}
		return f
	}
	return 0
}

// readTable reads a header and its rows. count comes from the text, so nothing
// is allocated for it until the lines are known to exist.
func (d *parsedDocument) readTable(lines []string, start, count int, keyed bool, rowDepth int) (Value, error) {
	fail := func(message string) (Value, error) { return Value{}, syntaxError(message) }
	features := &d.features
	if start >= len(lines) {
		return fail("Missing table header.")
	}
	fields := strings.Split(lines[start], "\t")
	keyCells := 0
	if keyed {
		if fields[0] != "@key" {
			return fail("Missing @key marker.")
		}
		fields = fields[1:]
		keyCells = 1
	}
	named := len(fields) > 0 && fields[len(fields)-1] == namedMarker
	if named {
		fields = fields[:len(fields)-1]
	}
	if len(fields) == 0 && !named {
		return fail("Missing table fields.")
	}

	headers := make([]parsedHeader, len(fields))
	root := &headerNode{}
	hasMod, nested := false, false
	active := 0
	for i, field := range fields {
		h, err := parseHeaderCell(field, func(raw string, segments int) (Value, error) {
			return readCell(raw, rowDepth+segments, nil)
		})
		if err != nil {
			return Value{}, err
		}
		if len(h.path) > maxHeaderSegments {
			return fail("Maximum header path is 8 segments.")
		}
		if rowDepth+len(h.path) > maxJSONDepth {
			return Value{}, depthError()
		}
		headers[i] = h
		if h.nullable >= 0 {
			hasMod = true
			features.add(featNullableNested)
		}
		if h.mod.kind != modNone {
			hasMod = true
			features.add(modifierFeatures(&h.mod))
		}
		if !h.mod.hoisted() {
			active++
		}
		nested = nested || len(h.path) > 1
	}
	for i := range headers {
		if err := root.insert(headers[i].path); err != nil {
			return Value{}, err
		}
	}
	d.compact = d.compact || hasMod
	features.add(featTable)
	if named {
		features.add(featNamed)
	}
	if keyed {
		features.add(featKeyed)
	}
	if nested {
		features.add(featNested)
	}
	ids := !keyed && len(fields) > 0 && fields[0] == "id"
	if ids {
		features.add(featID)
	}
	if count > len(lines)-start-1 {
		return fail("Row count mismatch.")
	}
	rows := lines[start+1 : start+1+count]

	breaks := map[int]*Object{}
	if named && !keyed && !hasMod && len(fields) > 1 {
		for i, line := range rows {
			cells := strings.SplitN(line, "\t", len(fields))
			if len(cells) == len(fields) {
				continue
			}
			row := NewObject()
			if err := readNamedFields(cells, row, rowDepth, features); err != nil {
				return Value{}, err
			}
			breaks[i] = row
		}
	}
	if len(breaks) > 0 {
		features.add(featEmpty | featBreakRow)
	}

	var list []Value
	object := NewObject()
	if !keyed {
		list = make([]Value, 0, count)
	}
	expected := active + keyCells
	trimmed := hasMod && !named
	for index, line := range rows {
		if row := breaks[index]; row != nil {
			list = append(list, ObjectValue(row))
			continue
		}
		var cells []string
		if line != "" || !trimmed && !(named && active == 0 && !keyed) {
			cells = strings.Split(line, "\t")
		}
		if trimmed {
			for len(cells) < expected {
				cells = append(cells, "")
			}
		}
		if len(cells) < expected || !named && len(cells) > expected {
			return fail("Wrong cell count.")
		}
		row := NewObject()
		if err := d.readRow(row, headers, cells[keyCells:], index, ids, fields, len(breaks) > 0, rowDepth); err != nil {
			return Value{}, err
		}
		if err := readNamedFields(cells[expected:], row, rowDepth, features); err != nil {
			return Value{}, err
		}
		if !keyed {
			list = append(list, ObjectValue(row))
			continue
		}
		if !safeID(cells[0]) || isEntryLookalike(cells[0]) {
			return fail("Invalid entry key.")
		}
		if err := setUnique(object, cells[0], ObjectValue(row)); err != nil {
			return Value{}, err
		}
	}
	if keyed {
		return ObjectValue(object), nil
	}
	return Array(list...), nil
}

func (d *parsedDocument) readRow(row *Object, headers []parsedHeader, cells []string, index int, ids bool,
	fields []string, labeled bool, rowDepth int) error {
	features := &d.features
	next := 0
	for column := range headers {
		h := &headers[column]
		m := &h.mod
		if m.hoisted() {
			val, err := m.value.clone(), error(nil)
			if m.kind != modConst {
				val, err = m.sequenceValue(index)
			}
			if err == nil {
				err = setPath(row, h.path, val)
			}
			if err != nil {
				return err
			}
			continue
		}
		raw := cells[next]
		next++

		var val Value
		var err error
		path := h.path
		switch {
		case raw == "" && m.kind == modDefault:
			val = m.value.clone()
		case raw == "" && m.kind == modTemplate && m.defaultRaw != "":
			var s string
			s, err = m.applyTemplate(m.defaultInner)
			val = String(s)
		case raw == "":
			if column == 0 && ids {
				return syntaxError("Missing string id.")
			}
			noteCell(raw, features)
			continue
		case m.kind == modTemplate:
			if raw[0] == '"' {
				features.add(featQuoted)
			}
			var inner, s string
			if inner, err = decodeTemplateInner(raw); err == nil {
				s, err = m.applyTemplate(inner)
			}
			val = String(s)
		case m.kind == modISO:
			var s string
			s, err = m.iso.expand(raw)
			val = String(s)
		case m.kind == modNone && h.nullable >= 0 && raw == "null":
			path = path[:h.nullable+1]
		default:
			if labeled {
				if cell, ok := strings.CutPrefix(raw, fields[column]+"="); ok {
					if column == 0 {
						return syntaxError("Unexpected label in first column.")
					}
					raw = cell
					features.add(featLabeledCell)
				}
			}
			if column == 0 && ids && m.kind == modNone {
				val = String(raw)
				break
			}
			noteCell(raw, features)
			val, err = readCell(raw, rowDepth+len(h.path), features)
		}
		if err == nil {
			err = setPath(row, path, val)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func readCount(text string) (int, error) {
	count, err := strconv.ParseUint(text, 10, 64)
	if err != nil || !allDigits(text) || count < 2 || count > maxSafeInt || count > math.MaxInt {
		return 0, syntaxError("Invalid table count.")
	}
	return int(count), nil
}

// matchRootCount returns the digits of a root table line such as [3].
func matchRootCount(line string) (string, bool) {
	if len(line) < 3 || line[0] != '[' || line[len(line)-1] != ']' {
		return "", false
	}
	digits := line[1 : len(line)-1]
	return digits, allDigits(digits)
}

// readBlock reads a table or a parent and child table, and returns the line
// after it.
func (d *parsedDocument) readBlock(lines []string, start, count int, keyed bool, rowDepth int) (Value, int, error) {
	if start >= len(lines) || !hasChildHeading(lines[start]) {
		v, err := d.readTable(lines, start, count, keyed, rowDepth)
		return v, start + count + 1, err
	}
	v, next, tagged, err := readChildTable(lines, start, count, keyed, rowDepth, d.readTable)
	if err != nil {
		return Value{}, 0, err
	}
	d.children = true
	d.features.add(featChild)
	if tagged {
		d.features.add(featChildTag)
	}
	return v, next, nil
}

func (d *parsedDocument) readBody(text string) error {
	lines := strings.Split(text, "\n")
	if len(lines) > 1 {
		if digits, ok := matchRootCount(lines[0]); ok {
			count, err := readCount(digits)
			if err != nil {
				return err
			}
			value, next, err := d.readBlock(lines, 1, count, false, 1)
			if err != nil {
				return err
			}
			if next != len(lines) {
				return syntaxError("Row count mismatch.")
			}
			d.value = value
			return nil
		}
	}
	if text == "{}" {
		d.value = ObjectValue(nil)
		return nil
	}
	if strings.HasPrefix(text, "[") {
		value, err := readCell(text, 0, &d.features)
		if err != nil {
			return err
		}
		if value.kind != KindArray {
			return syntaxError("Expected a JSON array.")
		}
		d.value = value
		return nil
	}

	root := NewObject()
	parents := map[string]bool{}
	for index := 0; index < len(lines); {
		entry, err := matchEntry(lines[index], true)
		if err != nil {
			return err
		}
		if entry == nil {
			return syntaxError("Expected root field.")
		}
		index++
		path := make([]string, len(entry.keys))
		for i, raw := range entry.keys {
			if path[i], err = readKey(raw); err != nil {
				return err
			}
		}
		if len(path) > 1 {
			d.paths = true
			d.features.add(featPath)
		}
		var value Value
		if digits := entry.listCount + entry.keyedCount; digits != "" {
			if entry.rest != "" {
				return syntaxError("Expected table header.")
			}
			count, err := readCount(digits)
			if err != nil {
				return err
			}
			value, index, err = d.readBlock(lines, index, count, entry.keyedCount != "", len(path)+1)
			if err != nil {
				return err
			}
		} else {
			raw, ok := strings.CutPrefix(entry.rest, " ")
			if !ok {
				return syntaxError("Expected scalar field.")
			}
			if strings.HasPrefix(raw, `"`) {
				d.features.add(featQuoted)
			}
			if value, err = readCell(raw, len(path), &d.features); err != nil {
				return err
			}
		}
		if err := setEntryPath(root, path, value, parents); err != nil {
			return err
		}
	}
	d.value = ObjectValue(root)
	return nil
}

func (d *parsedDocument) hasV17Syntax() bool { return d.features.has(featInline | featISO | featDict) }

// needsV17 reports whether no older format writes text for this value.
func (d *parsedDocument) needsV17(text string) bool {
	if d.hasV17Syntax() {
		return true
	}
	formats := []FormatVersion{Format14, Format16, Format13, Format11, Format10}
	switch {
	case d.compact:
		formats = []FormatVersion{Format16}
	case d.children:
		formats = []FormatVersion{Format15, Format16}
	case d.paths:
		formats = []FormatVersion{Format14, Format16, Format13, Format12}
	}
	for _, format := range formats {
		if encodeOlder(&d.value, format) == text {
			return false
		}
	}
	return true
}

func (d *parsedDocument) rules(v17 bool) string {
	if v17 {
		return rules17(d.features)
	}
	return d.features.rules()
}

func readDocument(text string) (*parsedDocument, error) {
	d := &parsedDocument{}
	if strings.HasPrefix(text, dictPrefix) {
		expanded, err := expandDict(text)
		if err != nil {
			return nil, err
		}
		text = expanded
		d.features.add(featDict)
	}
	if err := d.readBody(text); err != nil {
		return nil, err
	}
	return d, nil
}

func readCanonical(text string) (d *parsedDocument, v17 bool, err error) {
	if !utf8.ValidString(text) {
		return nil, false, syntaxError("Terset text must be valid UTF-8.")
	}
	if d, err = readDocument(text); err != nil {
		return nil, false, err
	}
	if !d.needsV17(text) {
		return d, false, nil
	}
	if canonical, err := encode17(&d.value); err == nil && canonical.Text == text {
		return d, true, nil
	}
	// The Rust package once wrote some 1.6 templates its own way.
	if !d.hasV17Syntax() && encodeCompact(&d.value, profileV16) == text {
		return d, false, nil
	}
	return nil, false, syntaxError("Noncanonical Terset text.")
}
