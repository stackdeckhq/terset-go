package terset

import (
	"strconv"
	"strings"
)

// encodeCell writes one value as an ordinary cell.
func encodeCell(v *Value) string {
	if v.kind == KindString && isBare(v.s) {
		return v.s
	}
	return stringifyJSON(v)
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

// readCell reads one ordinary cell. features may be nil.
func readCell(text string, depth int, features *ruleFeatures) (Value, error) {
	if text == "" {
		return Value{}, syntaxError("Empty values are allowed only as absent table cells.")
	}
	if depth > maxJSONDepth {
		return Value{}, depthError()
	}
	first := text[0]
	// Whole numbers of up to 15 digits need no JSON parser.
	if isDigit(first) && len(text) <= 15 && (first != '0' || len(text) == 1) && allDigits(text) {
		n, _ := strconv.ParseInt(text, 10, 64)
		return Number(float64(n)), nil
	}
	if first == '{' || first == '[' {
		v, err := parseJSONAtDepth(text, depth)
		if err != nil {
			if !isSyntax(err) {
				return Value{}, err
			}
			bareWords := false
			if v, bareWords, err = readInline(text, depth); err != nil {
				return Value{}, err
			}
			if bareWords {
				features.add(featInline)
			}
		}
		return v, checkValue(&v, depth, ErrSyntax, true)
	}
	if first == '"' || text == "true" || text == "false" || text == "null" ||
		((isDigit(first) || first == '-' || first == '+' || first == '.') && isNumberLike(text)) {
		v, err := parseJSONAtDepth(text, depth)
		if err != nil {
			return Value{}, err
		}
		return v, checkValue(&v, depth, ErrSyntax, true)
	}
	if !isBare(text) {
		return Value{}, syntaxError("Invalid bare text.")
	}
	return String(text), nil
}

func noteCell(raw string, features *ruleFeatures) {
	switch {
	case raw == "":
		features.add(featEmpty)
	case raw[0] == '"':
		features.add(featQuoted)
	case raw[0] == '{' || raw[0] == '[':
		features.add(featJSON)
	}
}

// readNamedCell splits name=value.
func readNamedCell(text string) (string, string, error) {
	end := 0
	if strings.HasPrefix(text, "\"") {
		if end = quotedEnd(text, 0); end < 0 {
			return "", "", syntaxError("Invalid field name.")
		}
	} else {
		if end = strings.IndexByte(text, '='); end < 0 {
			return "", "", syntaxError("Expected name=value cell.")
		}
		if !isSimpleSegment(text[:end]) {
			return "", "", syntaxError("Invalid field name.")
		}
	}
	if end >= len(text) || text[end] != '=' {
		return "", "", syntaxError("Expected name=value cell.")
	}
	key, err := readKey(text[:end])
	return key, text[end+1:], err
}

func readNamedFields(cells []string, row *Object, rowDepth int, features *ruleFeatures) error {
	for _, cell := range cells {
		key, raw, err := readNamedCell(cell)
		if err != nil {
			return err
		}
		noteCell(raw, features)
		val, err := readCell(raw, rowDepth+1, features)
		if err != nil {
			return err
		}
		if err := setUnique(row, key, val); err != nil {
			return err
		}
	}
	return nil
}
