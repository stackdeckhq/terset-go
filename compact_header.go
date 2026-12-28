package terset

import (
	"fmt"
	"strconv"
	"strings"
)

// Format 1.6 and 1.7 column modifiers: header syntax, dates and sequences.

const maxSafeInt = 9007199254740991 // 2^53 - 1

type compactProfile int

const (
	profileV16 compactProfile = iota
	profileV17
)

type modifierKind int

const (
	modNone     modifierKind = iota
	modConst                 // name==value
	modSeqInt                // name+=start,step
	modSeqStr                // name+=text with a counter
	modSeqISO                // name+=timestamp,step
	modTemplate              // name~prefix*suffix
	modDefault               // name=value
	modISO                   // name@mask
)

// columnModifier is one parsed or chosen header modifier. Only the fields of
// its kind are set.
type columnModifier struct {
	kind         modifierKind
	value        Value  // const, default
	encoded      string // const, default
	start        int64  // sequences, milliseconds for modSeqISO
	step         int64
	pad          int // modSeqStr digit width
	startText    string
	stepLabel    string // modSeqISO
	prefix       string // modSeqStr, modTemplate
	suffix       string
	mid          string // modTemplate, empty for one slot
	defaultInner string // modTemplate
	defaultRaw   string // modTemplate, empty for no default
	iso          *isoModifier
}

func (m *columnModifier) hoisted() bool {
	switch m.kind {
	case modConst, modSeqInt, modSeqStr, modSeqISO:
		return true
	}
	return false
}

func (m *columnModifier) heading() string {
	step := func() string {
		if m.step == 1 {
			return ""
		}
		return "," + strconv.FormatInt(m.step, 10)
	}
	switch m.kind {
	case modConst:
		return "==" + m.encoded
	case modSeqInt:
		return "+=" + strconv.FormatInt(m.start, 10) + step()
	case modSeqStr:
		return "+=" + m.startText + step()
	case modSeqISO:
		return "+=" + m.startText + "," + m.stepLabel
	case modTemplate:
		body := "~" + m.prefix + "*"
		if m.mid != "" {
			body += m.mid + "*"
		}
		body += m.suffix
		if m.defaultRaw != "" {
			body += "=" + m.defaultRaw
		}
		return body
	case modDefault:
		return "=" + m.encoded
	case modISO:
		return "@" + m.iso.mask
	}
	return ""
}

func checkedAdd(a, b int64) (int64, bool) {
	c := a + b
	return c, (c > a) == (b > 0)
}

func checkedMul(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	c := a * b
	if (a == -1 && b == -1<<63) || (b == -1 && a == -1<<63) || c/b != a {
		return 0, false
	}
	return c, true
}

// sequenceAt returns start + index*step, or false when it overflows.
func sequenceAt(start, step int64, index int) (int64, bool) {
	d, ok := checkedMul(int64(index), step)
	if !ok {
		return 0, false
	}
	return checkedAdd(start, d)
}

func isSafeInt(n int64) bool { return n >= -maxSafeInt && n <= maxSafeInt }

var timeUnits = []struct {
	name string
	ms   int64
}{{"d", 86400000}, {"h", 3600000}, {"m", 60000}, {"s", 1000}, {"ms", 1}}

// templateForbidden returns the index of the first character an affix cannot
// hold, or -1.
func templateForbidden(s string) int {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c == '*' || c == '=' || c == '~' || isTroubleAt(s, i) {
			return i
		}
	}
	return -1
}

// isIntText matches ^-?(?:0|[1-9]\d*)$.
func isIntText(s string) bool {
	s = strings.TrimPrefix(s, "-")
	return allDigits(s) && (len(s) == 1 || s[0] != '0')
}

func daysInMonth(year, month int64) int64 {
	switch month {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			return 29
		}
		return 28
	}
	return 31
}

// daysFromCivil counts days since 1970-01-01.
func daysFromCivil(y, m, d int64) int64 {
	if m <= 2 {
		y--
	}
	era := y
	if y < 0 {
		era -= 399
	}
	era /= 400
	yoe := y - era*400
	mp := m + 9
	if m > 2 {
		mp = m - 3
	}
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func civilFromDays(z int64) (year, month, day int64) {
	z += 719468
	era := z
	if z < 0 {
		era -= 146096
	}
	era /= 146097
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	year = yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	day = doy - (153*mp+2)/5 + 1
	month = mp - 9
	if mp < 10 {
		month = mp + 3
	}
	if month <= 2 {
		year++
	}
	return year, month, day
}

const isoUTCShape = "0000-00-00T00:00:00.000Z"

// isISOUTC reports whether s has the shape YYYY-MM-DDTHH:MM:SS.sssZ.
func isISOUTC(s string) bool {
	if len(s) != len(isoUTCShape) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if isoUTCShape[i] == '0' {
			if !isDigit(s[i]) {
				return false
			}
		} else if s[i] != isoUTCShape[i] {
			return false
		}
	}
	return true
}

func parseISOUTC(s string) (int64, bool) {
	if !isISOUTC(s) {
		return 0, false
	}
	num := func(from, to int) int64 {
		var v int64
		for _, c := range []byte(s[from:to]) {
			v = v*10 + int64(c-'0')
		}
		return v
	}
	year, month, day := num(0, 4), num(5, 7), num(8, 10)
	hour, minute, sec, ms := num(11, 13), num(14, 16), num(17, 19), num(20, 23)
	if month < 1 || month > 12 || day < 1 || day > daysInMonth(year, month) ||
		hour > 23 || minute > 59 || sec > 59 {
		return 0, false
	}
	// Four-digit years stay far inside the safe integer range.
	return daysFromCivil(year, month, day)*86400000 + hour*3600000 + minute*60000 + sec*1000 + ms, true
}

func formatISOUTC(ms int64) (string, bool) {
	days, rem := ms/86400000, ms%86400000
	if rem < 0 {
		days--
		rem += 86400000
	}
	year, month, day := civilFromDays(days)
	if year < 0 || year > 9999 {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d.%03dZ", year, month, day,
		rem/3600000, rem%3600000/60000, rem%60000/1000, rem%1000), true
}

// splitCounter splits s around its last run of digits.
func splitCounter(s string) (prefix, digits, suffix string, ok bool) {
	end := len(s)
	for end > 0 && !isDigit(s[end-1]) {
		end--
	}
	start := end
	for start > 0 && isDigit(s[start-1]) {
		start--
	}
	return s[:start], s[start:end], s[end:], start < end
}

// sequenceText writes a counter text. number is never negative.
func sequenceText(prefix string, number int64, pad int, suffix string) string {
	digits := strconv.FormatInt(number, 10)
	if len(digits) < pad {
		digits = strings.Repeat("0", pad-len(digits)) + digits
	}
	return prefix + digits + suffix
}

func (m *columnModifier) sequenceValue(index int) (Value, error) {
	n, ok := sequenceAt(m.start, m.step, index)
	switch m.kind {
	case modSeqInt:
		if !ok || !isSafeInt(n) {
			return Value{}, syntaxError("Sequence value out of safe integer range.")
		}
		return Number(float64(n)), nil
	case modSeqISO:
		if ok {
			if text, ok := formatISOUTC(n); ok {
				return String(text), nil
			}
		}
		return Value{}, syntaxError("Invalid timestamp sequence.")
	case modSeqStr:
		if !ok || n < 0 || n > maxSafeInt {
			return Value{}, syntaxError("Sequence value out of range.")
		}
		return String(sequenceText(m.prefix, n, m.pad, m.suffix)), nil
	}
	return Value{}, syntaxError("Not a sequence modifier.")
}

func decodeTemplateInner(raw string) (string, error) {
	if strings.HasPrefix(raw, "\"") {
		return parseJSONString(raw, false)
	}
	if !safeID(raw) {
		return "", syntaxError("Invalid bare text.")
	}
	return raw, nil
}

func (m *columnModifier) applyTemplate(inner string) (string, error) {
	if m.mid == "" {
		return m.prefix + inner + m.suffix, nil
	}
	bar := strings.IndexByte(inner, '|')
	if bar < 0 {
		return "", syntaxError("Invalid two-slot template cell.")
	}
	return m.prefix + inner[:bar] + m.mid + inner[bar+1:] + m.suffix, nil
}

type parsedHeader struct {
	path []string
	// nullable is the index of the nullable parent segment, or -1.
	nullable int
	mod      columnModifier
}

func parseStep(text string) (int64, error) {
	step, err := strconv.ParseInt(text, 10, 64)
	if !isIntText(text) || err != nil || step == 0 || !isSafeInt(step) {
		return 0, syntaxError("Invalid sequence step.")
	}
	return step, nil
}

func parseStringSequence(value, startText, stepText string, hasStep bool) (columnModifier, error) {
	fail := columnModifier{}
	prefix, digits, suffix, ok := splitCounter(value)
	if !ok {
		return fail, syntaxError("Invalid string sequence start.")
	}
	start, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || start > maxSafeInt {
		return fail, syntaxError("Invalid string sequence start.")
	}
	step := int64(1)
	if hasStep {
		if step, err = parseStep(stepText); err != nil {
			return fail, err
		}
	}
	return columnModifier{kind: modSeqStr, prefix: prefix, start: start, pad: len(digits),
		suffix: suffix, step: step, startText: startText}, nil
}

func parseISOStep(step string) (int64, bool) {
	if step == "" || step[0] < '1' || step[0] > '9' {
		return 0, false
	}
	split := 1
	for split < len(step) && isDigit(step[split]) {
		split++
	}
	amount, err := strconv.ParseInt(step[:split], 10, 64)
	if err != nil {
		return 0, false
	}
	for _, unit := range timeUnits {
		if unit.name == step[split:] {
			ms, ok := checkedMul(amount, unit.ms)
			return ms, ok && ms > 0 && ms <= maxSafeInt
		}
	}
	return 0, false
}

func parseSequence(spec string) (columnModifier, error) {
	fail := columnModifier{}
	if strings.HasPrefix(spec, "\"") {
		end := quotedEnd(spec, 0)
		if end < 0 || (end < len(spec) && spec[end] != ',') {
			return fail, syntaxError("Invalid sequence header.")
		}
		value, err := parseJSONString(spec[:end], false)
		if err != nil {
			return fail, err
		}
		if end == len(spec) {
			return parseStringSequence(value, spec, "", false)
		}
		return parseStringSequence(value, spec[:end], spec[end+1:], true)
	}
	startText, stepText := spec, ""
	comma := strings.LastIndexByte(spec, ',')
	if comma >= 0 {
		startText, stepText = spec[:comma], spec[comma+1:]
	}
	if isIntText(startText) {
		start, err := strconv.ParseInt(startText, 10, 64)
		if err != nil || !isSafeInt(start) {
			return fail, syntaxError("Invalid sequence start.")
		}
		step := int64(1)
		if comma >= 0 {
			if step, err = parseStep(stepText); err != nil {
				return fail, err
			}
		}
		return columnModifier{kind: modSeqInt, start: start, step: step}, nil
	}
	if isISOUTC(startText) && comma >= 0 {
		if step, ok := parseISOStep(stepText); ok {
			start, ok := parseISOUTC(startText)
			if !ok {
				return fail, syntaxError("Invalid timestamp sequence.")
			}
			return columnModifier{kind: modSeqISO, start: start, step: step,
				startText: startText, stepLabel: stepText}, nil
		}
	}
	if !safeID(startText) {
		return fail, syntaxError("Invalid sequence header.")
	}
	return parseStringSequence(startText, startText, stepText, comma >= 0)
}

func parseTemplate(body string) (columnModifier, error) {
	fail := columnModifier{}
	invalid := func() error { return syntaxError("Invalid template header.") }
	star := strings.IndexByte(body, '*')
	if star < 0 {
		return fail, invalid()
	}
	m := columnModifier{kind: modTemplate, prefix: body[:star]}
	tail := body[star+1:]
	if star2 := strings.IndexByte(tail, '*'); star2 >= 0 {
		m.mid = tail[:star2]
		tail = tail[star2+1:]
		if utf16Len(m.mid) < 4 || strings.IndexByte(m.mid, '|') >= 0 ||
			templateForbidden(m.mid) >= 0 || strings.IndexByte(tail, '*') >= 0 {
			return fail, invalid()
		}
	}
	m.suffix = tail
	eq := strings.IndexByte(tail, '=')
	if eq >= 0 {
		m.suffix, m.defaultRaw = tail[:eq], tail[eq+1:]
	}
	if templateForbidden(m.prefix) >= 0 || templateForbidden(m.suffix) >= 0 {
		return fail, invalid()
	}
	if eq >= 0 {
		if m.defaultRaw == "" {
			return fail, syntaxError("Invalid template default.")
		}
		var err error
		if m.defaultInner, err = decodeTemplateInner(m.defaultRaw); err != nil {
			return fail, err
		}
	}
	return m, nil
}

// parseHeaderPath reads the name part of a header cell.
func parseHeaderPath(raw string) (path []string, nullable, end int, err error) {
	nullable = -1
	invalid := func() ([]string, int, int, error) { return nil, -1, 0, syntaxError("Invalid header.") }
	if strings.HasPrefix(raw, "\"") {
		if end = quotedEnd(raw, 0); end < 0 {
			return invalid()
		}
		key, err := readKey(raw[:end])
		if err != nil {
			return nil, -1, 0, err
		}
		return []string{key}, -1, end, nil
	}
	if end = strings.IndexAny(raw, "=+~@"); end < 0 {
		end = len(raw)
	}
	parts := strings.Split(raw[:end], ".")
	for i, part := range parts {
		if strings.HasSuffix(part, "?") {
			if i == len(parts)-1 || nullable >= 0 {
				return invalid()
			}
			nullable = i
			part = part[:len(part)-1]
		}
		if !isSimpleSegment(part) {
			return invalid()
		}
		path = append(path, part)
	}
	return path, nullable, end, nil
}

// parseHeaderCell reads one header cell and its modifier. readValue reads the
// value of a constant or default, which sits below all segments of the path.
func parseHeaderCell(raw string, readValue func(raw string, segments int) (Value, error)) (parsedHeader, error) {
	path, nullable, end, err := parseHeaderPath(raw)
	if err != nil {
		return parsedHeader{}, err
	}
	h := parsedHeader{path: path, nullable: nullable}
	rest := raw[end:]
	switch {
	case rest == "":
	case rest[0] == '@':
		if nullable >= 0 {
			return parsedHeader{}, syntaxError("Invalid ISO header.")
		}
		h.mod.kind = modISO
		h.mod.iso, err = parseISOMask(rest[1:])
	case strings.HasPrefix(rest, "=="):
		if rest == "==" {
			return parsedHeader{}, syntaxError("Invalid constant header.")
		}
		h.mod.kind, h.mod.encoded = modConst, rest[2:]
		h.mod.value, err = readValue(rest[2:], len(path))
	case strings.HasPrefix(rest, "+="):
		if rest == "+=" {
			return parsedHeader{}, syntaxError("Invalid sequence header.")
		}
		h.mod, err = parseSequence(rest[2:])
	case rest[0] == '~':
		h.mod, err = parseTemplate(rest[1:])
	case rest[0] == '=':
		if rest == "=" {
			return parsedHeader{}, syntaxError("Invalid default header.")
		}
		h.mod.kind, h.mod.encoded = modDefault, rest[1:]
		h.mod.value, err = readValue(rest[1:], len(path))
	default:
		return parsedHeader{}, syntaxError("Invalid header.")
	}
	if err != nil {
		return parsedHeader{}, err
	}
	return h, nil
}

func hasHeaderModifier(raw string) bool {
	if strings.HasPrefix(raw, "\"") {
		end := quotedEnd(raw, 0)
		return end >= 0 && end < len(raw)
	}
	return strings.ContainsAny(raw, "=+~@") || strings.Contains(raw, "?.")
}

func isHoistedHeading(heading string) bool {
	if strings.HasPrefix(heading, "\"") {
		end := quotedEnd(heading, 0)
		return end >= 0 && (strings.HasPrefix(heading[end:], "==") || strings.HasPrefix(heading[end:], "+="))
	}
	for _, mark := range []string{"==", "+="} {
		if at := strings.Index(heading, mark); at > 0 && !strings.ContainsAny(heading[:at], "~=") {
			return true
		}
	}
	return false
}
