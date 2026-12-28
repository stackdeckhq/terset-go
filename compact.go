package terset

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Choosing the header modifier of a Format 1.6 or 1.7 column.

// columnValue is one present value of a column.
type columnValue struct {
	row int
	val *Value
}

// utf16Len counts UTF-16 code units. A lone surrogate counts as one.
func utf16Len(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i]&0xc0 != 0x80 {
			n++
			if s[i] >= 0xf0 {
				n++
			}
		}
	}
	return n
}

func encodeTemplateInner(inner string, lone func(string) bool) string {
	if safeID(inner) && inner[0] != '"' && (lone == nil || !lone(inner)) {
		return inner
	}
	return quoteJSON(inner)
}

func encodeTwoSlots(inner string, start, end int, lone func(string) bool) string {
	return encodeTemplateInner(inner[:start]+"|"+inner[end:], lone)
}

// templateScanText swaps each lone surrogate for U+2028. Both take three bytes
// and one UTF-16 unit, and no affix may hold either, so offsets still fit the
// source text.
func templateScanText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	out := []byte(s)
	for i := range out {
		if isSurrogateAt(s, i) {
			copy(out[i:], "\u2028")
		}
	}
	return string(out)
}

func trimEdgeStart(s string) string { return strings.TrimLeftFunc(s, isEdgeWhitespace) }
func trimEdgeEnd(s string) string   { return strings.TrimRightFunc(s, isEdgeWhitespace) }

func allContain(texts []string, part string) bool {
	for _, s := range texts {
		if !strings.Contains(s, part) {
			return false
		}
	}
	return true
}

// interiorConstant finds the longest text of at least four units that every
// inner shares, or "".
func interiorConstant(inners []string) string {
	if len(inners) < 3 {
		return ""
	}
	base := inners[0]
	baseLen := utf16Len(base)
	for _, s := range inners[1:] {
		if n := utf16Len(s); n < baseLen {
			base, baseLen = s, n
		}
	}
	if baseLen < 5 || baseLen > 128 {
		return ""
	}
	bad := func(s string) bool { return strings.IndexByte(s, '|') >= 0 || templateForbidden(s) >= 0 }
	best, bestLen := "", 0
	for start := range base {
		end, units := start, 0
		for end < len(base) && units < 4 {
			r, size := utf8.DecodeRuneInString(base[end:])
			end += size
			units++
			if r > 0xffff {
				units++
			}
		}
		if units != 4 || bad(base[start:end]) || !allContain(inners, base[start:end]) {
			continue
		}
		for end < len(base) {
			r, size := utf8.DecodeRuneInString(base[end:])
			// The middle grows one code unit at a time and stops at half a
			// surrogate pair.
			if r > 0xffff {
				break
			}
			next := base[start : end+size]
			if bad(next) || !allContain(inners, next) {
				break
			}
			end += size
		}
		mid := base[start:end]
		midLen := utf16Len(mid)
		if midLen <= bestLen {
			continue
		}
		splits := true
		for _, s := range inners {
			if strings.IndexByte(s[:strings.Index(s, mid)], '|') >= 0 {
				splits = false
				break
			}
		}
		if splits {
			best, bestLen = mid, midLen
		}
	}
	return best
}

func safeAffix(s string) string {
	if templateForbidden(s) >= 0 {
		return ""
	}
	return s
}

// commonAffixes returns the shared prefix and suffix that a template can hold.
func commonAffixes(texts []string) (string, string) {
	if len(texts) < 2 {
		return "", ""
	}
	prefix, suffix := texts[0], texts[0]
	for _, s := range texts[1:] {
		n := 0
		for n < len(prefix) && n < len(s) && prefix[n] == s[n] {
			n++
		}
		for n > 0 && n < len(prefix) && !utf8.RuneStart(prefix[n]) {
			n--
		}
		prefix = prefix[:n]

		n = 0
		for n < len(suffix) && n < len(s) && suffix[len(suffix)-1-n] == s[len(s)-1-n] {
			n++
		}
		for n > 0 && !utf8.RuneStart(suffix[len(suffix)-n]) {
			n--
		}
		suffix = suffix[len(suffix)-n:]
	}
	if bad := templateForbidden(prefix); bad >= 0 {
		prefix = prefix[:bad]
	}
	if trimEdgeStart(prefix) != prefix {
		prefix = ""
	}
	for bad := templateForbidden(suffix); bad >= 0; bad = templateForbidden(suffix) {
		_, size := utf8.DecodeRuneInString(suffix[bad:])
		suffix = suffix[bad+size:]
	}
	if trimEdgeEnd(suffix) != suffix {
		suffix = ""
	}
	// The two affixes must not overlap in the shortest text.
	keep := math.MaxInt
	for _, s := range texts {
		keep = min(keep, utf16Len(s))
	}
	keep -= utf16Len(prefix)
	start := len(suffix)
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(suffix[:start])
		units := 1
		if r > 0xffff {
			units = 2
		}
		if units > keep {
			break
		}
		keep -= units
		start -= size
	}
	suffix = suffix[start:]
	return safeAffix(trimEdgeStart(prefix)), safeAffix(trimEdgeEnd(suffix))
}

func isSafeWhole(n float64) bool { return n == math.Trunc(n) && math.Abs(n) <= maxSafeInt }

// detectSequence expects a value in every row.
func detectSequence(values []columnValue) *columnModifier {
	if len(values) < 3 {
		return nil
	}
	v0, v1 := values[0].val, values[1].val
	if v0.kind == KindNumber && v1.kind == KindNumber && isSafeWhole(v0.n) && isSafeWhole(v1.n) {
		start := int64(v0.n)
		step := int64(v1.n) - start
		if step == 0 || !isSafeInt(step) {
			return nil
		}
		for i := 2; i < len(values); i++ {
			want, ok := sequenceAt(start, step, i)
			if !ok || !isSafeInt(want) || values[i].val.kind != KindNumber || values[i].val.n != float64(want) {
				return nil
			}
		}
		return &columnModifier{kind: modSeqInt, start: start, step: step}
	}
	if v0.kind != KindString || v1.kind != KindString {
		return nil
	}
	s0, s1 := v0.s, v1.s
	if m := detectISOSequence(values, s0, s1); m != nil {
		return m
	}
	return detectStringSequence(values, s0, s1)
}

func detectISOSequence(values []columnValue, s0, s1 string) *columnModifier {
	t0, ok0 := parseISOUTC(s0)
	t1, ok1 := parseISOUTC(s1)
	step := t1 - t0
	if !ok0 || !ok1 || step <= 0 {
		return nil
	}
	for i := range values {
		at, ok := sequenceAt(t0, step, i)
		if !ok {
			return nil
		}
		text, ok := formatISOUTC(at)
		if !ok || values[i].val.kind != KindString || values[i].val.s != text {
			return nil
		}
	}
	label := ""
	for _, unit := range timeUnits {
		if step%unit.ms == 0 {
			label = strconv.FormatInt(step/unit.ms, 10) + unit.name
			break
		}
	}
	return &columnModifier{kind: modSeqISO, start: t0, step: step, startText: s0, stepLabel: label}
}

func detectStringSequence(values []columnValue, s0, s1 string) *columnModifier {
	pre0, num0, suf0, ok0 := splitCounter(s0)
	pre1, num1, suf1, ok1 := splitCounter(s1)
	if !ok0 || !ok1 || pre0 != pre1 || suf0 != suf1 {
		return nil
	}
	// The dot in the counter pattern does not match a line end.
	if strings.ContainsAny(pre0, "\n\r\u2028\u2029") {
		return nil
	}
	start, err0 := strconv.ParseInt(num0, 10, 64)
	next, err1 := strconv.ParseInt(num1, 10, 64)
	if err0 != nil || err1 != nil || start > maxSafeInt || next > maxSafeInt || start == next {
		return nil
	}
	step := next - start
	for i := range values {
		n, ok := sequenceAt(start, step, i)
		if !ok || n < 0 || n > maxSafeInt || values[i].val.kind != KindString ||
			values[i].val.s != sequenceText(pre0, n, len(num0), suf0) {
			return nil
		}
	}
	startText := s0
	if !safeID(s0) || s0[0] == '"' || isIntText(s0) || strings.IndexByte(s0, ',') >= 0 || isISOUTC(s0) {
		startText = quoteJSON(s0)
	}
	return &columnModifier{kind: modSeqStr, prefix: pre0, start: start, pad: len(num0),
		suffix: suf0, step: step, startText: startText}
}

func dominant(count, rows int, v17 bool) bool {
	if v17 {
		return count >= 3 && float64(count) >= 0.6*float64(rows)
	}
	return count >= 2
}

// mostCommon returns the index of the first cell with the highest count.
func mostCommon(cells []string) (index, count int) {
	type tally struct{ first, count int }
	at := make(map[string]int, len(cells))
	var tallies []tally
	for i, cell := range cells {
		if t, ok := at[cell]; ok {
			tallies[t].count++
		} else {
			at[cell] = len(tallies)
			tallies = append(tallies, tally{i, 1})
		}
	}
	for _, t := range tallies {
		if t.count > count {
			index, count = t.first, t.count
		}
	}
	return index, count
}

func totalLen(cells []string) int {
	n := 0
	for _, c := range cells {
		n += len(c)
	}
	return n
}

type modifierChoice struct {
	rows      int
	writeCell func(*Value) string
	rawID     bool
	hoist     bool
	lone      func(string) bool // texts that a one-cell row must quote, or nil
	profile   compactProfile
}

// chooseModifier picks the modifier that saves the most bytes for a column.
func chooseModifier(values []columnValue, c modifierChoice) columnModifier {
	none := columnModifier{}
	if c.rows < 3 || len(values) < 2 {
		return none
	}
	full := len(values) == c.rows
	v17 := c.profile == profileV17
	if c.hoist && full {
		if m, ok := chooseHoisted(values, c); ok {
			return m
		}
	}

	cells := make([]string, len(values))
	written := make([]string, len(values))
	texts := make([]string, 0, len(values))
	for i, v := range values {
		written[i] = c.writeCell(v.val)
		cells[i] = written[i]
		if v.val.kind == KindString {
			if c.rawID && utf8.ValidString(v.val.s) {
				cells[i] = v.val.s
			}
			texts = append(texts, v.val.s)
		}
	}
	base := totalLen(cells)
	best, bestSaved := none, 0

	if full {
		index, count := mostCommon(cells)
		if dominant(count, c.rows, v17) && cells[index] != "" && written[index][0] != '=' {
			encoded := written[index]
			size := 1 + len(encoded)
			for _, cell := range written {
				if cell != encoded {
					size += len(cell)
				}
			}
			if base-size > bestSaved {
				bestSaved = base - size
				best = columnModifier{kind: modDefault, value: *values[index].val, encoded: encoded}
			}
		}
	}
	if len(texts) == len(values) {
		if m, ok := chooseTemplate(texts, base, bestSaved, full, c, v17); ok {
			return m
		}
	}
	return best
}

// chooseHoisted picks a constant or sequence, which leave the rows.
func chooseHoisted(values []columnValue, c modifierChoice) (columnModifier, bool) {
	size := func(v *Value) int {
		if c.rawID && v.kind == KindString {
			return len(v.s)
		}
		return len(c.writeCell(v))
	}
	first := values[0].val
	same := true
	for _, v := range values[1:] {
		if !v.val.Equal(*first) {
			same = false
			break
		}
	}
	if same {
		encoded := c.writeCell(first)
		if c.rows*(size(first)+1)-1 > 2+len(encoded) {
			return columnModifier{kind: modConst, value: *first, encoded: encoded}, true
		}
	}
	if seq := detectSequence(values); seq != nil {
		total := 0
		for _, v := range values {
			total += size(v.val) + 1
		}
		if total-1 > len(seq.heading()) {
			return *seq, true
		}
	}
	return columnModifier{}, false
}

// chooseTemplate returns a template or ISO modifier that saves more than
// bestSaved.
func chooseTemplate(texts []string, base, bestSaved int, full bool, c modifierChoice, v17 bool) (columnModifier, bool) {
	best, found := columnModifier{}, false
	take := func(saved int, m columnModifier) {
		if saved > bestSaved {
			best, bestSaved, found = m, saved, true
		}
	}
	scanned := make([]string, len(texts))
	for i, s := range texts {
		scanned[i] = templateScanText(s)
	}
	prefix, suffix := commonAffixes(scanned)
	template := columnModifier{kind: modTemplate, prefix: prefix, suffix: suffix}
	scanInners := make([]string, len(texts))
	rawInners := make([]string, len(texts))
	inners := make([]string, len(texts))
	for i, s := range texts {
		scanInners[i] = scanned[i][len(prefix) : len(s)-len(suffix)]
		rawInners[i] = s[len(prefix) : len(s)-len(suffix)]
		inners[i] = encodeTemplateInner(rawInners[i], c.lone)
	}
	cellBytes := totalLen(inners)
	headerBytes := 2 + len(prefix) + len(suffix)
	take(base-cellBytes-headerBytes, template)

	if full {
		index, count := mostCommon(inners)
		top := inners[index]
		if dominant(count, c.rows, v17) && top != "" && !strings.ContainsAny(top, "\t\n*") {
			saved := base - (cellBytes - count*len(top)) - (headerBytes + 1 + len(top))
			withDefault := template
			withDefault.defaultInner, withDefault.defaultRaw = rawInners[index], top
			take(saved, withDefault)
		}
	}
	if mid := interiorConstant(scanInners); mid != "" {
		size := headerBytes + 1 + len(mid)
		for i, s := range scanInners {
			at := strings.Index(s, mid)
			size += len(encodeTwoSlots(rawInners[i], at, at+len(mid), c.lone))
		}
		twoSlots := template
		twoSlots.mid = mid
		take(base-size, twoSlots)
	}
	if v17 {
		if iso := isoMask(scanned); iso != nil {
			take(iso.savings(base, len(texts)), columnModifier{kind: modISO, iso: iso})
		}
	}
	return best, found
}

// encodeCell writes a value under the modifier. An empty text means the
// default.
func (m *columnModifier) encodeCell(v *Value, writeCell func(*Value) string, lone func(string) bool) string {
	switch {
	case m.kind == modISO && v.kind == KindString:
		return m.iso.pack(v.s)
	case m.kind == modDefault:
		if cell := writeCell(v); cell != m.encoded {
			return cell
		}
		return ""
	case m.kind == modTemplate && v.kind == KindString:
		inner := v.s[len(m.prefix) : len(v.s)-len(m.suffix)]
		cell := ""
		if m.mid != "" {
			at := strings.Index(inner, m.mid)
			cell = encodeTwoSlots(inner, at, at+len(m.mid), lone)
		} else {
			cell = encodeTemplateInner(inner, lone)
		}
		if m.defaultRaw != "" && cell == m.defaultRaw {
			return ""
		}
		return cell
	}
	return writeCell(v)
}
