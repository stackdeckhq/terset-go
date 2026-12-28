package terset

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxSafeInteger = 9007199254740992.0 // 2^53

// formatNumber writes a finite number as Number.prototype.toString does.
func formatNumber(n float64) string {
	return string(appendNumber(nil, n))
}

func appendNumber(out []byte, n float64) []byte {
	if n == 0 {
		return append(out, '0')
	}
	if n == math.Trunc(n) && math.Abs(n) < maxSafeInteger {
		return strconv.AppendInt(out, int64(n), 10)
	}
	if n < 0 {
		out = append(out, '-')
		n = -n
	}
	sci := strconv.FormatFloat(n, 'e', -1, 64)
	e := strings.IndexByte(sci, 'e')
	exp, _ := strconv.Atoi(sci[e+1:])
	digits := sci[:1]
	if e > 2 {
		digits += sci[2:e]
	}
	point := exp + 1
	switch {
	case point > 0 && point <= 21:
		if point >= len(digits) {
			out = append(out, digits...)
			for i := len(digits); i < point; i++ {
				out = append(out, '0')
			}
			return out
		}
		out = append(out, digits[:point]...)
		out = append(out, '.')
		return append(out, digits[point:]...)
	case point > -6 && point <= 0:
		out = append(out, "0."...)
		for i := 0; i < -point; i++ {
			out = append(out, '0')
		}
		return append(out, digits...)
	}
	out = append(out, digits[0])
	if len(digits) > 1 {
		out = append(out, '.')
		out = append(out, digits[1:]...)
	}
	out = append(out, 'e')
	if exp >= 0 {
		out = append(out, '+')
	}
	return strconv.AppendInt(out, int64(exp), 10)
}

const hexDigits = "0123456789abcdef"

// isSurrogateAt reports whether s has a WTF-8 surrogate at i.
func isSurrogateAt(s string, i int) bool {
	return i+2 < len(s) && s[i] == 0xed && s[i+1] >= 0xa0 && s[i+1] <= 0xbf &&
		s[i+2] >= 0x80 && s[i+2] <= 0xbf
}

func surrogateAt(s string, i int) uint16 {
	return 0xd000 | uint16(s[i+1]&0x3f)<<6 | uint16(s[i+2]&0x3f)
}

// validWTF8 reports whether s is UTF-8 with, at most, lone surrogates added.
// A high surrogate directly before a low one must be one 4-byte character.
func validWTF8(s string) bool {
	if utf8.ValidString(s) {
		return true
	}
	afterHigh := false
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			afterHigh = false
			i++
			continue
		}
		if isSurrogateAt(s, i) {
			low := surrogateAt(s, i) >= 0xdc00
			if low && afterHigh {
				return false
			}
			afterHigh = !low
			i += 3
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			return false
		}
		afterHigh = false
		i += size
	}
	return true
}

// appendJSONString writes s as JSON.stringify does. Lone surrogates are
// written as lowercase escapes.
func appendJSONString(out []byte, s string) []byte {
	out = append(out, '"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' && c != 0xed {
			i++
			continue
		}
		if c == 0xed {
			if !isSurrogateAt(s, i) {
				i++
				continue
			}
			out = append(out, s[start:i]...)
			u := surrogateAt(s, i)
			out = append(out, '\\', 'u', 'd', hexDigits[u>>8&15], hexDigits[u>>4&15], hexDigits[u&15])
			i += 3
			start = i
			continue
		}
		out = append(out, s[start:i]...)
		switch c {
		case '"':
			out = append(out, '\\', '"')
		case '\\':
			out = append(out, '\\', '\\')
		case '\b':
			out = append(out, '\\', 'b')
		case '\t':
			out = append(out, '\\', 't')
		case '\n':
			out = append(out, '\\', 'n')
		case '\f':
			out = append(out, '\\', 'f')
		case '\r':
			out = append(out, '\\', 'r')
		default:
			out = append(out, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&15])
		}
		i++
		start = i
	}
	out = append(out, s[start:]...)
	return append(out, '"')
}

func quoteJSON(s string) string {
	return string(appendJSONString(make([]byte, 0, len(s)+2), s))
}

// appendJSON writes v as compact JSON, with number as the spelling of numbers.
func appendJSON(out []byte, v *Value, number func([]byte, float64) []byte) []byte {
	switch v.kind {
	case KindBool:
		return strconv.AppendBool(out, v.b)
	case KindNumber:
		return number(out, v.n)
	case KindString:
		return appendJSONString(out, v.s)
	case KindArray:
		out = append(out, '[')
		for i := range v.a {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendJSON(out, &v.a[i], number)
		}
		return append(out, ']')
	case KindObject:
		out = append(out, '{')
		members := v.o.ordered()
		for i := range members {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendJSONString(out, members[i].Key)
			out = append(out, ':')
			out = appendJSON(out, &members[i].Value, number)
		}
		return append(out, '}')
	}
	return append(out, "null"...)
}

func stringifyJSON(v *Value) string { return string(appendJSON(nil, v, appendNumber)) }

// checkValue walks v and rejects what JSON or Terset cannot hold: nesting past
// 500 levels, invalid strings, NaN, infinities and, when strict, -0.
func checkValue(v *Value, depth int, kind ErrorKind, strict bool) error {
	if depth > maxJSONDepth {
		return depthError()
	}
	switch v.kind {
	case KindNumber:
		if math.IsNaN(v.n) || math.IsInf(v.n, 0) || (strict && v.n == 0 && math.Signbit(v.n)) {
			return newError(kind, "Numbers must be finite and must not be negative zero.")
		}
	case KindString:
		if !validWTF8(v.s) {
			return newError(kind, "Strings must be valid UTF-8.")
		}
	case KindArray:
		for i := range v.a {
			if err := checkValue(&v.a[i], depth+1, kind, strict); err != nil {
				return err
			}
		}
	case KindObject:
		for i := range v.o.members {
			if !validWTF8(v.o.members[i].Key) {
				return newError(kind, "Object keys must be valid UTF-8.")
			}
			if err := checkValue(&v.o.members[i].Value, depth+1, kind, strict); err != nil {
				return err
			}
		}
	}
	return nil
}

type jsonParser struct {
	s   string
	pos int
}

func (p *jsonParser) skipSpace() {
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

// peek returns the next byte, or 0 at the end. A raw NUL is never valid JSON.
func (p *jsonParser) peek() byte {
	if p.pos < len(p.s) {
		return p.s[p.pos]
	}
	return 0
}

func (p *jsonParser) digit() bool { c := p.peek(); return c >= '0' && c <= '9' }

func (p *jsonParser) value(depth int) (Value, error) {
	if depth > maxJSONDepth {
		return Value{}, depthError()
	}
	p.skipSpace()
	if p.pos >= len(p.s) {
		return Value{}, syntaxError("Unexpected end of JSON input.")
	}
	word := func(text string, v Value) (Value, error) {
		if !strings.HasPrefix(p.s[p.pos:], text) {
			return Value{}, syntaxError("Invalid JSON token.")
		}
		p.pos += len(text)
		return v, nil
	}
	switch c := p.s[p.pos]; {
	case c == 'n':
		return word("null", Null())
	case c == 't':
		return word("true", Bool(true))
	case c == 'f':
		return word("false", Bool(false))
	case c == '"':
		s, err := p.str()
		return String(s), err
	case c == '[':
		return p.array(depth)
	case c == '{':
		return p.object(depth)
	case c == '-' || (c >= '0' && c <= '9'):
		n, err := p.number()
		return Number(n), err
	}
	return Value{}, syntaxError("Unexpected token in JSON.")
}

func (p *jsonParser) hex4() (uint16, error) {
	if p.pos+4 > len(p.s) {
		return 0, syntaxError("Invalid Unicode escape in JSON string.")
	}
	var val uint16
	for i := 0; i < 4; i++ {
		c := p.s[p.pos]
		p.pos++
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, syntaxError("Invalid hex digit in Unicode escape.")
		}
		val = val<<4 | uint16(c)
	}
	return val, nil
}

func (p *jsonParser) str() (string, error) {
	if p.peek() != '"' {
		return "", syntaxError("Expected '\"'.")
	}
	p.pos++
	start := p.pos
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '"' {
			p.pos++
			return p.s[start : p.pos-1], nil
		}
		if c == '\\' || c < 0x20 {
			break
		}
		p.pos++
	}
	out := append(make([]byte, 0, p.pos-start+16), p.s[start:p.pos]...)
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '"' {
			p.pos++
			return string(out), nil
		}
		if c < 0x20 {
			return "", syntaxError("Unescaped control character in JSON string.")
		}
		if c != '\\' {
			out = append(out, c)
			p.pos++
			continue
		}
		p.pos++
		if p.pos >= len(p.s) {
			return "", syntaxError("Unterminated escape in JSON string.")
		}
		esc := p.s[p.pos]
		p.pos++
		switch esc {
		case '"', '\\', '/':
			out = append(out, esc)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			unit, err := p.hex4()
			if err != nil {
				return "", err
			}
			if unit < 0xd800 || unit > 0xdfff {
				out = utf8.AppendRune(out, rune(unit))
				continue
			}
			if unit < 0xdc00 && strings.HasPrefix(p.s[p.pos:], "\\u") {
				saved := p.pos
				p.pos += 2
				low, err := p.hex4()
				if err != nil {
					return "", err
				}
				if low >= 0xdc00 && low <= 0xdfff {
					out = utf8.AppendRune(out, 0x10000+(rune(unit)-0xd800)<<10+rune(low)-0xdc00)
					continue
				}
				p.pos = saved
			}
			out = append(out, 0xe0|byte(unit>>12), 0x80|byte(unit>>6&0x3f), 0x80|byte(unit&0x3f))
		default:
			return "", syntaxError("Invalid escape character in JSON string.")
		}
	}
	return "", syntaxError("Unterminated JSON string.")
}

// scanNumber moves past one JSON number and returns its text.
func (p *jsonParser) scanNumber() (string, error) {
	start := p.pos
	if p.peek() == '-' {
		p.pos++
	}
	if p.peek() == '0' {
		p.pos++
	} else if p.digit() {
		for p.digit() {
			p.pos++
		}
	} else {
		return "", syntaxError("Invalid JSON number.")
	}
	if p.peek() == '.' {
		p.pos++
		if !p.digit() {
			return "", syntaxError("Invalid JSON number fraction.")
		}
		for p.digit() {
			p.pos++
		}
	}
	if c := p.peek(); c == 'e' || c == 'E' {
		p.pos++
		if c := p.peek(); c == '+' || c == '-' {
			p.pos++
		}
		if !p.digit() {
			return "", syntaxError("Invalid JSON number exponent.")
		}
		for p.digit() {
			p.pos++
		}
	}
	return p.s[start:p.pos], nil
}

func (p *jsonParser) number() (float64, error) {
	text, err := p.scanNumber()
	if err != nil {
		return 0, err
	}
	// The grammar is already checked, so the only possible error is overflow.
	// JSON.parse reads that as an infinity, which every encoder then rejects.
	n, _ := strconv.ParseFloat(text, 64)
	return n, nil
}

func (p *jsonParser) array(depth int) (Value, error) {
	p.pos++
	items := []Value{}
	p.skipSpace()
	if p.peek() == ']' {
		p.pos++
		return Value{kind: KindArray, a: items}, nil
	}
	for {
		item, err := p.value(depth + 1)
		if err != nil {
			return Value{}, err
		}
		items = append(items, item)
		p.skipSpace()
		switch p.peek() {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return Value{kind: KindArray, a: items}, nil
		default:
			return Value{}, syntaxError("Expected ',' or ']' in JSON array.")
		}
	}
}

func (p *jsonParser) object(depth int) (Value, error) {
	p.pos++
	obj := NewObject()
	p.skipSpace()
	if p.peek() == '}' {
		p.pos++
		return ObjectValue(obj), nil
	}
	for {
		p.skipSpace()
		if p.peek() != '"' {
			return Value{}, syntaxError("Expected string key in JSON object.")
		}
		key, err := p.str()
		if err != nil {
			return Value{}, err
		}
		p.skipSpace()
		if p.peek() != ':' {
			return Value{}, syntaxError("Expected ':' after JSON object key.")
		}
		p.pos++
		val, err := p.value(depth + 1)
		if err != nil {
			return Value{}, err
		}
		obj.Set(key, val)
		p.skipSpace()
		switch p.peek() {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return ObjectValue(obj), nil
		default:
			return Value{}, syntaxError("Expected ',' or '}' in JSON object.")
		}
	}
}

func parseJSONAtDepth(text string, depth int) (Value, error) {
	p := jsonParser{s: text}
	v, err := p.value(depth)
	if err != nil {
		return Value{}, err
	}
	p.skipSpace()
	if p.pos != len(p.s) {
		return Value{}, syntaxError("Unexpected trailing characters in JSON.")
	}
	return v, nil
}

// ParseJSON reads one JSON document. It keeps member order, reads numbers as
// binary64 and keeps lone surrogate escapes. A repeated key keeps its first
// position and its last value, as JSON.parse does.
func ParseJSON(data []byte) (Value, error) {
	if !utf8.Valid(data) {
		return Value{}, syntaxError("JSON text must be valid UTF-8.")
	}
	return parseJSONAtDepth(string(data), 0)
}

// parseJSONString reads one JSON string literal that fills text.
func parseJSONString(text string, allowTrailingSpaces bool) (string, error) {
	p := jsonParser{s: text}
	s, err := p.str()
	if err != nil {
		return "", err
	}
	for allowTrailingSpaces && p.peek() == ' ' {
		p.pos++
	}
	if p.pos != len(p.s) {
		return "", syntaxError("Unexpected trailing characters after JSON string.")
	}
	return s, nil
}

func validUTF8(s string) bool { return utf8.ValidString(s) }
