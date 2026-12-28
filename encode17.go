package terset

import (
	"math"
	"strconv"
	"strings"
)

func isFramed(raw string) bool {
	return raw != "" && (raw[0] == '{' || raw[0] == '[')
}

func inlineFromJSON(raw string) (string, error) {
	v, err := ParseJSON([]byte(raw))
	if err != nil {
		return "", err
	}
	return inlineText(&v), nil
}

func inlineRaw(raw string) string {
	if isFramed(raw) {
		if text, err := inlineFromJSON(raw); err == nil {
			return text
		}
	}
	return raw
}

func inlineNamedCell(cell string) string {
	end := -1
	if strings.HasPrefix(cell, `"`) {
		end = quotedEnd(cell, 0)
	} else if i := strings.IndexByte(cell, '='); i >= 0 && isSimpleSegment(cell[:i]) {
		end = i
	}
	if end < 0 || end >= len(cell) || cell[end] != '=' {
		return cell
	}
	return cell[:end+1] + inlineRaw(cell[end+1:])
}

func inlineTable(lines []string, start, count int, keyed bool, out []string) ([]string, int, error) {
	header := lines[start]
	if hasChildHeading(header) {
		next := start + 1
		for row := 0; row <= count; row++ {
			for next < len(lines) && strings.HasPrefix(lines[next], " ") {
				next++
			}
			if row < count {
				next++
			}
		}
		return append(out, lines[start:next]...), next, nil
	}
	offset := 0
	if keyed {
		offset = 1
	}
	fields := strings.Split(header, "\t")[offset:]
	if n := len(fields); n > 0 && fields[n-1] == namedMarker {
		fields = fields[:n-1]
	}
	var active []modifierKind
	for _, field := range fields {
		h, err := parseHeaderCell(field, func(raw string, _ int) (Value, error) { return readCell(raw, 0, nil) })
		if err != nil {
			return nil, 0, err
		}
		if !h.mod.hoisted() {
			active = append(active, h.mod.kind)
		}
	}
	rawIDs := !keyed && len(fields) > 0 && fields[0] == "id"
	out = append(out, header)
	next := start + 1 + count
	for _, row := range lines[start+1 : next] {
		cells := strings.Split(row, "\t")
		for i := range cells {
			column := i - offset
			switch {
			case column < 0 || rawIDs && column == 0:
			case column >= len(active):
				cells[i] = inlineNamedCell(cells[i])
			case active[column] != modTemplate && active[column] != modISO:
				cells[i] = inlineRaw(cells[i])
			}
		}
		out = append(out, strings.Join(cells, "\t"))
	}
	return out, next, nil
}

// inlineDocument rewrites JSON cells of a compact document as inline text.
func inlineDocument(text string) (string, error) {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	if len(lines) > 1 {
		if digits, ok := matchRootCount(lines[0]); ok {
			count, err := strconv.Atoi(digits)
			if err != nil {
				return "", syntaxError("Invalid table count.")
			}
			out, _, err = inlineTable(lines, 1, count, false, append(out, lines[0]))
			if err != nil {
				return "", err
			}
			return strings.Join(out, "\n"), nil
		}
	}
	if strings.HasPrefix(text, "[") {
		return inlineFromJSON(text)
	}
	for index := 0; index < len(lines); {
		line := lines[index]
		index++
		entry, err := matchEntry(line, true)
		if err != nil {
			return "", err
		}
		if entry == nil {
			out = append(out, line)
			continue
		}
		digits := entry.listCount
		if digits == "" {
			digits = entry.keyedCount
		}
		if digits != "" {
			count, err := strconv.Atoi(digits)
			if err != nil {
				return "", syntaxError("Invalid table count.")
			}
			out, index, err = inlineTable(lines, index, count, entry.keyedCount != "", append(out, line))
			if err != nil {
				return "", err
			}
		} else if raw, ok := strings.CutPrefix(entry.rest, " "); ok && isFramed(raw) {
			inline, err := inlineFromJSON(raw)
			if err != nil {
				return "", err
			}
			out = append(out, line[:len(line)-len(raw)]+inline)
		} else {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n"), nil
}

// flatDocument writes one entry per root field with no tables.
func flatDocument(v *Value) string {
	if v.kind != KindObject {
		return inlineText(v)
	}
	if v.o.Len() == 0 {
		return "{}"
	}
	var lines []string
	for _, m := range v.o.ordered() {
		cell := ""
		if m.Value.kind == KindString {
			cell = encodeCell(&m.Value)
		} else {
			cell = inlineText(&m.Value)
		}
		lines = append(lines, keyText(m.Key)+": "+cell)
	}
	return strings.Join(lines, "\n")
}

// encode17 returns the cheapest Format 1.7 text and its rules. The cost is the
// estimated tokens of both. A candidate that does not read back is skipped.
func encode17(v *Value) (EncodedWithRules, error) {
	want := stringifyJSON(v)
	best, bestCost := EncodedWithRules{}, math.MaxInt
	try := func(text string) {
		parsed, err := readDocument(text)
		if err != nil || stringifyJSON(&parsed.value) != want {
			return
		}
		rules := parsed.rules(parsed.needsV17(text))
		if cost := estimateTokens(text) + estimateTokens(rules); cost < bestCost {
			best, bestCost = EncodedWithRules{text, rules}, cost
		}
	}

	compact := encodeCompact(v, profileV17)
	try(compact)
	inline, err := inlineDocument(compact)
	if err != nil {
		inline = compact
	}
	if inline != compact {
		try(inline)
	}
	if flat := flatDocument(v); flat != compact && flat != inline {
		try(flat)
	}
	if bestCost == math.MaxInt {
		return best, inputError("No Format 1.7 candidate.")
	}
	for _, text := range dictCandidates(best.Text) {
		try(text)
	}
	return best, nil
}
