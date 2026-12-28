package terset

import "strings"

// Format 1.7 inline values: JSON containers whose plain strings and keys are
// written without quotes.

func stopsWord(c byte) bool {
	switch c {
	case ',', ':', '{', '}', '[', ']', '"', '\\':
		return true
	}
	return false
}

func wordEnd(s string) int {
	for i := 0; i < len(s); i++ {
		if stopsWord(s[i]) {
			return i
		}
	}
	return len(s)
}

func appendWord(out []byte, s string) []byte {
	if wordEnd(s) == len(s) && isBare(s) {
		return append(out, s...)
	}
	return appendJSONString(out, s)
}

func appendInline(out []byte, v *Value) []byte {
	switch v.kind {
	case KindString:
		return appendWord(out, v.s)
	case KindArray:
		out = append(out, '[')
		for i := range v.a {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendInline(out, &v.a[i])
		}
		return append(out, ']')
	case KindObject:
		out = append(out, '{')
		members := v.o.ordered()
		for i := range members {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendWord(out, members[i].Key)
			out = append(out, ':')
			out = appendInline(out, &members[i].Value)
		}
		return append(out, '}')
	}
	return appendJSON(out, v, appendNumber)
}

func inlineText(v *Value) string { return string(appendInline(nil, v)) }

func invalidInline() error { return syntaxError("Invalid inline value.") }

type inlineReader struct {
	rest      string
	bareWords bool
}

func (r *inlineReader) consume(c byte) bool {
	if r.rest != "" && r.rest[0] == c {
		r.rest = r.rest[1:]
		return true
	}
	return false
}

func (r *inlineReader) quoted() (string, error) {
	end := quotedEnd(r.rest, 0)
	if end < 0 {
		return "", invalidInline()
	}
	s, err := parseJSONString(r.rest[:end], false)
	if err != nil {
		return "", err
	}
	r.rest = r.rest[end:]
	return s, nil
}

func (r *inlineReader) token() string {
	end := wordEnd(r.rest)
	token := r.rest[:end]
	r.rest = r.rest[end:]
	return token
}

func (r *inlineReader) word(token string) (string, error) {
	if !isBare(token) {
		return "", invalidInline()
	}
	r.bareWords = true
	return token, nil
}

func (r *inlineReader) value(depth int) (Value, error) {
	if depth > maxJSONDepth {
		return Value{}, depthError()
	}
	if r.rest != "" {
		switch r.rest[0] {
		case '{':
			return r.object(depth)
		case '[':
			return r.array(depth)
		case '"':
			s, err := r.quoted()
			return String(s), err
		}
	}
	token := r.token()
	switch token {
	case "true":
		return Bool(true), nil
	case "false":
		return Bool(false), nil
	case "null":
		return Null(), nil
	}
	if isNumberLike(token) {
		// The JSON parser enforces the stricter JSON number grammar.
		return parseJSONAtDepth(token, depth)
	}
	s, err := r.word(token)
	return String(s), err
}

func (r *inlineReader) object(depth int) (Value, error) {
	r.consume('{')
	obj := NewObject()
	if r.consume('}') {
		return ObjectValue(obj), nil
	}
	for {
		var key string
		var err error
		if strings.HasPrefix(r.rest, "\"") {
			key, err = r.quoted()
		} else {
			key, err = r.word(r.token())
		}
		if err != nil {
			return Value{}, err
		}
		if !r.consume(':') {
			return Value{}, invalidInline()
		}
		val, err := r.value(depth + 1)
		if err != nil {
			return Value{}, err
		}
		if err := setUnique(obj, key, val); err != nil {
			return Value{}, err
		}
		if r.consume('}') {
			return ObjectValue(obj), nil
		}
		if !r.consume(',') {
			return Value{}, invalidInline()
		}
	}
}

func (r *inlineReader) array(depth int) (Value, error) {
	r.consume('[')
	items := []Value{}
	if r.consume(']') {
		return Value{kind: KindArray, a: items}, nil
	}
	for {
		item, err := r.value(depth + 1)
		if err != nil {
			return Value{}, err
		}
		items = append(items, item)
		if r.consume(']') {
			return Value{kind: KindArray, a: items}, nil
		}
		if !r.consume(',') {
			return Value{}, invalidInline()
		}
	}
}

// readInline reads an inline value and reports whether it used bare words.
func readInline(text string, depth int) (Value, bool, error) {
	r := inlineReader{rest: text}
	v, err := r.value(depth)
	if err != nil {
		return Value{}, false, err
	}
	if r.rest != "" {
		return Value{}, false, invalidInline()
	}
	return v, r.bareWords, nil
}
