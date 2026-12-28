package terset

import "strings"

// isoModifier is a Format 1.7 packed ISO column. Each # in the mask is one
// digit that the cell gives.
type isoModifier struct {
	mask  string
	slots int
}

// isoScan is a cursor over an ISO 8601 text. ok turns false on a mismatch.
type isoScan struct {
	rest string
	ok   bool
}

func (s *isoScan) digits(count int) {
	if !s.ok || len(s.rest) < count || !allDigits(s.rest[:count]) {
		s.ok = false
		return
	}
	s.rest = s.rest[count:]
}

func (s *isoScan) take(c byte) bool {
	if s.ok && s.rest != "" && s.rest[0] == c {
		s.rest = s.rest[1:]
		return true
	}
	return false
}

func (s *isoScan) need(c byte) { s.ok = s.take(c) }

func (s *isoScan) timePair() {
	s.digits(2)
	s.need(':')
	s.digits(2)
}

func isISO(value string) bool {
	s := &isoScan{rest: value, ok: true}
	s.digits(4)
	s.need('-')
	s.digits(2)
	s.need('-')
	s.digits(2)
	if s.take('T') {
		s.timePair()
		if s.take(':') {
			s.digits(2)
			if s.take('.') {
				s.digits(1)
				for s.ok && s.rest != "" && isDigit(s.rest[0]) {
					s.rest = s.rest[1:]
				}
			}
		}
		if !s.take('Z') && (s.take('+') || s.take('-')) {
			s.timePair()
		}
	}
	return s.ok && s.rest == ""
}

// isoMask returns the shared mask of at least three ISO texts, or nil.
func isoMask(values []string) *isoModifier {
	if len(values) < 3 {
		return nil
	}
	first := values[0]
	for _, v := range values {
		if len(v) != len(first) || !isISO(v) {
			return nil
		}
	}
	mask := []byte(first)
	slots := 0
	for i := range mask {
		same, digits := true, true
		for _, v := range values {
			same = same && v[i] == first[i]
			digits = digits && isDigit(v[i])
		}
		if same {
			continue
		}
		if !digits {
			return nil
		}
		mask[i] = '#'
		slots++
	}
	if slots == 0 {
		return nil
	}
	return &isoModifier{mask: string(mask), slots: slots}
}

func parseISOMask(mask string) (*isoModifier, error) {
	slots := strings.Count(mask, "#")
	for i := 0; i < len(mask); i++ {
		if !isDigit(mask[i]) && strings.IndexByte("#TZ:.+-", mask[i]) < 0 {
			slots = 0
			break
		}
	}
	if slots == 0 {
		return nil, syntaxError("Invalid ISO header.")
	}
	return &isoModifier{mask: mask, slots: slots}, nil
}

func (m *isoModifier) pack(value string) string {
	out := make([]byte, 0, m.slots)
	for i := 0; i < len(m.mask) && i < len(value); i++ {
		if m.mask[i] == '#' {
			out = append(out, value[i])
		}
	}
	return string(out)
}

func (m *isoModifier) expand(raw string) (string, error) {
	if len(raw) != m.slots || !allDigits(raw) {
		return "", syntaxError("Invalid packed ISO cell.")
	}
	out := []byte(m.mask)
	next := 0
	for i := range out {
		if out[i] == '#' {
			out[i] = raw[next]
			next++
		}
	}
	if !isISO(string(out)) {
		return "", syntaxError("Invalid packed ISO cell.")
	}
	return string(out), nil
}

func (m *isoModifier) savings(cellBytes, present int) int {
	return cellBytes - (m.slots*present + 1 + len(m.mask))
}
