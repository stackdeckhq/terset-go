package terset

import (
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	dictPrefix   = "@dict "
	dictIndex    = "0123456789abcdefghijklmnopqrstuvwxyz"
	minTerm      = 5   // UTF-16 units
	maxTerm      = 256 // UTF-16 units
	minUses      = 3
	markerTokens = 2
)

type pieceKind int

const (
	pieceWord pieceKind = iota
	pieceNumber
	pieceSymbol
	pieceSpace
)

func pieceOf(r rune) pieceKind {
	switch {
	case isEdgeWhitespace(r):
		return pieceSpace
	case isUnicodeLetter(r):
		return pieceWord
	case isUnicodeNumber(r):
		return pieceNumber
	}
	return pieceSymbol
}

func runeUTF16(r rune) int {
	if r > 0xffff {
		return 2
	}
	return 1
}

// estimateTokens estimates the tokens of valid UTF-8 text. Encode uses it to
// choose between candidate texts, so it must match the other packages exactly.
func estimateTokens(text string) int {
	quarters := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		i += size
		kind := pieceOf(r)
		// A word, number or symbol run can absorb one leading space.
		if r == ' ' && i < len(text) {
			if next, size := utf8.DecodeRuneInString(text[i:]); !isEdgeWhitespace(next) {
				r, kind = next, pieceOf(next)
				i += size
			}
		}
		length, count := runeUTF16(r), 1
		for i < len(text) && (kind != pieceNumber || count < 3) {
			next, size := utf8.DecodeRuneInString(text[i:])
			if pieceOf(next) != kind {
				break
			}
			i += size
			length += runeUTF16(next)
			count++
		}
		switch {
		case kind == pieceWord:
			quarters += 4 * ((length + 6) / 7)
		case kind == pieceSymbol && length > 2:
			quarters += length + 2
		default:
			quarters += 4
		}
	}
	return (quarters + 3) / 4
}

func isComponent(r rune) bool { return r == '_' || isUnicodeLetter(r) || isUnicodeNumber(r) }

func componentEnd(cell string, start int) int {
	for i, r := range cell[start:] {
		if !isComponent(r) {
			return start + i
		}
	}
	return len(cell)
}

func addSegments(cell string, found map[string]bool) {
	var parts [][2]int
	for index := 0; index < len(cell); {
		r, size := utf8.DecodeRuneInString(cell[index:])
		if !isComponent(r) {
			index += size
			continue
		}
		start := index
		parts = parts[:0]
		for {
			end := componentEnd(cell, index)
			parts = append(parts, [2]int{index, end})
			index = end
			if end >= len(cell)-1 || strings.IndexByte("-./:@", cell[end]) < 0 {
				break
			}
			if next, _ := utf8.DecodeRuneInString(cell[end+1:]); !isComponent(next) {
				break
			}
			index++
		}
		found[cell[start:index]] = true
		for i, part := range parts {
			for _, last := range parts[i:min(i+4, len(parts))] {
				found[cell[part[0]:last[1]]] = true
			}
		}
	}
}

// lessUTF16 orders valid UTF-8 strings by UTF-16 code units.
func lessUTF16(a, b string) bool {
	for len(a) > 0 && len(b) > 0 {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if ra != rb {
			return firstUnit(ra) < firstUnit(rb) || firstUnit(ra) == firstUnit(rb) && ra < rb
		}
		a, b = a[na:], b[nb:]
	}
	return len(a) < len(b)
}

func firstUnit(r rune) rune {
	if r > 0xffff {
		r, _ = utf16.EncodeRune(r)
	}
	return r
}

func candidateTerms(text string) []string {
	uses := map[string]int{}
	found := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		for _, cell := range strings.Split(line, "\t") {
			clear(found)
			found[cell] = true
			addSegments(cell, found)
			for term := range found {
				if n := utf16Len(term); n >= minTerm && n <= maxTerm && strings.IndexByte(term, '^') < 0 {
					uses[term]++
				}
			}
		}
	}
	type scoredTerm struct {
		term string
		gain int
	}
	var scored []scoredTerm
	for term, n := range uses {
		if n < minUses {
			continue
		}
		if gain := n*(estimateTokens(term)-markerTokens) - estimateTokens(quoteJSON(term)) - 1; gain > 0 {
			scored = append(scored, scoredTerm{term, gain})
		}
	}
	// Gain, then text, is a total order, so the map order above cannot leak.
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].gain != scored[j].gain {
			return scored[i].gain > scored[j].gain
		}
		return lessUTF16(scored[i].term, scored[j].term)
	})
	terms := make([]string, len(scored))
	for i := range scored {
		terms[i] = scored[i].term
	}
	return terms
}

func substitute(text string, terms []string) string {
	ordered := append([]string(nil), terms...)
	sort.Slice(ordered, func(i, j int) bool {
		if a, b := utf16Len(ordered[i]), utf16Len(ordered[j]); a != b {
			return a > b
		}
		return lessUTF16(ordered[i], ordered[j])
	})
	var starts [256]bool
	for _, term := range ordered {
		starts[term[0]] = true
	}
	used := map[string]int{}
	var body strings.Builder
	body.Grow(len(text))
	dictionary := []byte(dictPrefix + "[")
next:
	for i := 0; i < len(text); {
		if starts[text[i]] {
			for _, term := range ordered {
				if !strings.HasPrefix(text[i:], term) {
					continue
				}
				index, ok := used[term]
				if !ok {
					index = len(used)
					used[term] = index
					if index > 0 {
						dictionary = append(dictionary, ',')
					}
					dictionary = appendJSONString(dictionary, term)
				}
				body.WriteByte('^')
				body.WriteByte(dictIndex[index])
				i += len(term)
				continue next
			}
		}
		body.WriteByte(text[i])
		if text[i] == '^' {
			body.WriteByte('^')
		}
		i++
	}
	return string(dictionary) + "]\n" + body.String()
}

func dictCandidates(text string) []string {
	terms := candidateTerms(text)
	var out []string
	last := 0
	for _, size := range []int{1, 4, 8, 16, len(dictIndex)} {
		if size = min(size, len(terms)); size > last {
			out = append(out, substitute(text, terms[:size]))
			last = size
		}
	}
	return out
}

func expandDict(text string) (string, error) {
	header, body, ok := strings.Cut(text[len(dictPrefix):], "\n")
	if !ok {
		return "", syntaxError("Missing dictionary body.")
	}
	list, err := ParseJSON([]byte(header))
	if err != nil {
		return "", err
	}
	if list.kind != KindArray || len(list.a) == 0 || len(list.a) > len(dictIndex) {
		return "", syntaxError("Invalid dictionary.")
	}
	for _, entry := range list.a {
		if entry.kind != KindString {
			return "", syntaxError("Invalid dictionary entry.")
		}
		if n := utf16Len(entry.s); n < minTerm || n > maxTerm || strings.ContainsAny(entry.s, "^\t\n") {
			return "", syntaxError("Invalid dictionary entry.")
		}
	}
	var expanded strings.Builder
	expanded.Grow(len(body))
	for {
		plain, marker, ok := strings.Cut(body, "^")
		expanded.WriteString(plain)
		if !ok {
			return expanded.String(), nil
		}
		if marker == "" {
			return "", syntaxError("Invalid dictionary reference.")
		}
		if marker[0] == '^' {
			expanded.WriteByte('^')
		} else {
			index := strings.IndexByte(dictIndex, marker[0])
			if index < 0 || index >= len(list.a) {
				return "", syntaxError("Invalid dictionary reference.")
			}
			// Canonical text writes lone surrogates as JSON escapes.
			if !utf8.ValidString(list.a[index].s) {
				return "", syntaxError("Noncanonical Terset text.")
			}
			expanded.WriteString(list.a[index].s)
		}
		body = marker[1:]
	}
}
