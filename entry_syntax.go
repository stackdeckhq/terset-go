package terset

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxJSONDepth      = 500
	maxEntrySegments  = 8
	maxHeaderSegments = 8
	maxChildDepth     = 3
	namedMarker       = "name=value"
	childSuffix       = "[]"
	childTag          = "\t "
)

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isKeyStart(c byte) bool { return isLetter(c) || c == '_' || c == '$' }

func isKeyContinue(c byte) bool {
	return isLetter(c) || isDigit(c) || c == '_' || c == '$' || c == '.' || c == '-'
}

func isSimpleKey(s string) bool {
	if s == "" || !isKeyStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isKeyContinue(s[i]) {
			return false
		}
	}
	return true
}

func isSimpleSegment(s string) bool {
	return isSimpleKey(s) && strings.IndexByte(s, '.') < 0
}

func isEdgeWhitespace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0d, r >= 0x2000 && r <= 0x200a:
		return true
	}
	switch r {
	case 0x20, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return false
}

// isTroubleAt reports whether a control character or line separator starts at i.
func isTroubleAt(s string, i int) bool {
	switch c := s[i]; {
	case c <= 0x1f || c == 0x7f:
		return true
	case c == 0xc2:
		return i+1 < len(s) && s[i+1] == 0x85
	case c == 0xe2:
		return i+2 < len(s) && s[i+1] == 0x80 && (s[i+2] == 0xa8 || s[i+2] == 0xa9)
	}
	return false
}

func hasTroubleChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if isTroubleAt(s, i) {
			return true
		}
	}
	return false
}

// safeID reports whether s can stand as an unquoted id. Lone surrogates never
// can.
func safeID(s string) bool {
	if s == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	return !isEdgeWhitespace(first) && !isEdgeWhitespace(last) && !hasTroubleChar(s) && utf8.ValidString(s)
}

// isNumberLike matches ^[-+]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][-+]?\d+)?$.
func isNumberLike(s string) bool {
	i := 0
	digits := func() bool {
		from := i
		for i < len(s) && isDigit(s[i]) {
			i++
		}
		return i > from
	}
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	whole := digits()
	if i < len(s) && s[i] == '.' {
		i++
		if frac := digits(); !whole && !frac {
			return false
		}
	} else if !whole {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if !digits() {
			return false
		}
	}
	return i == len(s)
}

func isReservedWord(s string) bool {
	switch s {
	case "true", "false", "null", "undefined", "NaN", "Infinity", "-Infinity":
		return true
	}
	return false
}

// isBare reports whether s can be written as an unquoted string cell.
func isBare(s string) bool {
	if !safeID(s) {
		return false
	}
	c := s[0]
	if c == '"' || c == '{' || c == '[' {
		return false
	}
	if (isDigit(c) || c == '-' || c == '+' || c == '.') && isNumberLike(s) {
		return false
	}
	return !isReservedWord(s)
}

// quotedEnd returns the index just past the quoted text that starts at start,
// or -1.
func quotedEnd(text string, start int) int {
	if start >= len(text) || text[start] != '"' {
		return -1
	}
	for i := start + 1; i < len(text); {
		switch text[i] {
		case '"':
			return i + 1
		case '\\':
			i++
			if i >= len(text) {
				return -1
			}
			r, size := utf8.DecodeRuneInString(text[i:])
			if r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 {
				return -1
			}
			i += size
		default:
			i++
		}
	}
	return -1
}

type entryMatch struct {
	keys       []string
	listCount  string // digits of [n], empty when absent
	keyedCount string // digits of {n}, empty when absent
	rest       string
}

// matchEntry matches a root entry line. It returns nil when text is not one.
func matchEntry(text string, paths bool) (*entryMatch, error) {
	var keys []string
	start := 0
	for {
		if start >= len(text) {
			return nil, nil
		}
		end := start
		if text[start] == '"' {
			if end = quotedEnd(text, start); end < 0 {
				return nil, nil
			}
		} else if isKeyStart(text[start]) {
			end++
			for end < len(text) && isKeyContinue(text[end]) {
				end++
			}
		} else {
			return nil, nil
		}
		keys = append(keys, text[start:end])
		if !paths || end >= len(text) || text[end] != '/' {
			return matchEntryTail(keys, text[end:]), nil
		}
		if len(keys) == maxEntrySegments {
			return nil, syntaxError("Maximum entry path is 8 segments.")
		}
		start = end + 1
	}
}

func matchEntryTail(keys []string, tail string) *entryMatch {
	m := &entryMatch{keys: keys}
	pos := 0
	if tail != "" && (tail[0] == '[' || tail[0] == '{') {
		closer := byte(']')
		if tail[0] == '{' {
			closer = '}'
		}
		pos = 1
		for pos < len(tail) && isDigit(tail[pos]) {
			pos++
		}
		if pos == 1 || pos >= len(tail) || tail[pos] != closer {
			return nil
		}
		if closer == ']' {
			m.listCount = tail[1:pos]
		} else {
			m.keyedCount = tail[1:pos]
		}
		pos++
	}
	if pos >= len(tail) || tail[pos] != ':' {
		return nil
	}
	m.rest = tail[pos+1:]
	return m
}

func isEntryLookalike(text string) bool {
	m, err := matchEntry(text, false)
	return err == nil && m != nil
}

// keyText writes a key bare when it can be, otherwise as a JSON string.
func keyText(key string) string {
	if isSimpleKey(key) {
		return key
	}
	return quoteJSON(key)
}

func readKey(text string) (string, error) {
	if isSimpleKey(text) {
		return text, nil
	}
	if !strings.HasPrefix(text, "\"") {
		return "", syntaxError("Invalid field name.")
	}
	return parseJSONString(text, false)
}

func setUnique(target *Object, key string, val Value) error {
	if target.has(key) {
		return syntaxError("Duplicate key " + strings.ToValidUTF8(key, "\uFFFD") + ".")
	}
	target.pushUnique(key, val)
	return nil
}

// setPath sets a nested path and makes the objects on the way.
func setPath(target *Object, path []string, val Value) error {
	if len(path) == 0 {
		return syntaxError("Empty column path.")
	}
	last := len(path) - 1
	for _, key := range path[:last] {
		next := target.lookup(key)
		if next == nil {
			target.pushUnique(key, ObjectValue(nil))
			next = target.lookup(key)
		}
		if next.kind != KindObject {
			return syntaxError("Conflicting column paths.")
		}
		target = next.o
	}
	return setUnique(target, path[last], val)
}

// setEntryPath sets a root entry. parents holds the paths that entries built,
// so a whole entry cannot collide with a built parent.
func setEntryPath(target *Object, path []string, val Value, parents map[string]bool) error {
	if len(path) == 0 {
		return syntaxError("Expected root field.")
	}
	conflict := func() error { return syntaxError("Duplicate or conflicting entry path.") }
	prefix := ""
	last := len(path) - 1
	for _, key := range path[:last] {
		prefix = joinPath(prefix, key)
		next := target.lookup(key)
		if next == nil {
			target.pushUnique(key, ObjectValue(nil))
			next = target.lookup(key)
			parents[prefix] = true
		} else if !parents[prefix] {
			return conflict()
		}
		if next.kind != KindObject {
			return conflict()
		}
		target = next.o
	}
	if target.has(path[last]) && (len(path) > 1 || parents[joinPath(prefix, path[last])]) {
		return conflict()
	}
	return setUnique(target, path[last], val)
}

// joinPath adds a segment to a path key. The length prefix keeps it
// unambiguous for any segment text.
func joinPath(prefix, segment string) string {
	return prefix + strconv.Itoa(len(segment)) + ":" + segment
}
