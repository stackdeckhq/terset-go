package terset

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

func oneOption(opts []EncodeOptions) (EncodeOptions, error) {
	switch len(opts) {
	case 0:
		return EncodeOptions{}, nil
	case 1:
		return opts[0], nil
	}
	return EncodeOptions{}, inputError("Expected at most one EncodeOptions value.")
}

func prepareJSON(data []byte, opts []EncodeOptions) (Value, EncodeOptions, error) {
	o, err := oneOption(opts)
	if err != nil {
		return Value{}, EncodeOptions{}, err
	}
	value, err := ParseJSON(data)
	if err != nil {
		return Value{}, EncodeOptions{}, err
	}
	if err := checkRawJSONIntegers(string(data)); err != nil {
		return Value{}, EncodeOptions{}, err
	}
	return value, o, nil
}

// EncodeJSON encodes a JSON object or array and keeps object key order. It
// rejects raw JSON integer literals (no decimal point or exponent) outside the
// IEEE 754 safe integer range (-(2^53 - 1) to 2^53 - 1), such as
// 9007199254740993, so large IDs are never silently rounded and DecodeJSON
// output always round-trips back through EncodeJSON. Use ParseJSON directly
// when IEEE 754 binary64 rounding is intended.
func EncodeJSON(data []byte, opts ...EncodeOptions) (string, error) {
	value, o, err := prepareJSON(data, opts)
	if err != nil {
		return "", err
	}
	return EncodeWith(value, o)
}

// EncodeJSONWithRules encodes raw JSON bytes and returns its fitted reading
// rules in one pass. It enforces the same exact-integer checks as EncodeJSON.
func EncodeJSONWithRules(data []byte, opts ...EncodeOptions) (EncodedWithRules, error) {
	value, o, err := prepareJSON(data, opts)
	if err != nil {
		return EncodedWithRules{}, err
	}
	return EncodeWithRules(value, o)
}

// DecodeJSON decodes Terset text to compact JSON.
func DecodeJSON(text string) ([]byte, error) {
	value, err := Decode(text)
	if err != nil {
		return nil, err
	}
	out, err := value.ToCompactJSON()
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

func prepareGoValue(v any, opts []EncodeOptions) (Value, EncodeOptions, error) {
	o, err := oneOption(opts)
	if err != nil {
		return Value{}, EncodeOptions{}, err
	}
	if err := checkGoValue(v); err != nil {
		return Value{}, EncodeOptions{}, err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return Value{}, EncodeOptions{}, inputError(err.Error())
	}
	if err := checkIntegers(string(data)); err != nil {
		return Value{}, EncodeOptions{}, err
	}
	value, err := ParseJSON(data)
	if err != nil {
		return Value{}, EncodeOptions{}, err
	}
	// A json.Marshaler can write a lone surrogate as an escape.
	if !validGoText(&value) {
		return Value{}, EncodeOptions{}, goStringError()
	}
	return value, o, nil
}

// Marshal encodes any Go value that encoding/json can encode as an object or an
// array. It follows json struct tags and keeps the field order. It rejects an
// integer that binary64 cannot hold exactly, such as 9007199254740993, negative
// zero, and text that is not valid UTF-8 or holds a lone surrogate. An integer
// field with the string option of its json tag can hold any value.
//
// Custom json.Marshaler and encoding.TextMarshaler values are delegated
// directly to encoding/json (never invoked twice). Integers from a
// json.Marshaler or a json.Number are checked in their JSON form, where the
// shortest digits of a binary64 number also pass.
func Marshal(v any, opts ...EncodeOptions) (string, error) {
	value, o, err := prepareGoValue(v, opts)
	if err != nil {
		return "", err
	}
	return EncodeWith(value, o)
}

// MarshalWithRules encodes any Go value supported by Marshal and returns its
// fitted reading rules in one pass, skipping the second decode that calling
// RulesFor after Marshal performs.
func MarshalWithRules(v any, opts ...EncodeOptions) (EncodedWithRules, error) {
	value, o, err := prepareGoValue(v, opts)
	if err != nil {
		return EncodedWithRules{}, err
	}
	return EncodeWithRules(value, o)
}

// Unmarshal decodes Terset text into dst, which follows the rules of
// json.Unmarshal. Integers keep their exact value in integer types. It rejects
// text with a lone surrogate, which a Go string cannot hold as UTF-8.
func Unmarshal(text string, dst any) error {
	value, err := Decode(text)
	if err != nil {
		return err
	}
	if !validGoText(&value) {
		return goStringError()
	}
	return json.Unmarshal(appendJSON(nil, &value, appendExactNumber), dst)
}

// validGoText reports whether every string and key in v is valid UTF-8.
func validGoText(v *Value) bool {
	switch v.kind {
	case KindString:
		return utf8.ValidString(v.s)
	case KindArray:
		for i := range v.a {
			if !validGoText(&v.a[i]) {
				return false
			}
		}
	case KindObject:
		for i := range v.o.members {
			if m := &v.o.members[i]; !utf8.ValidString(m.Key) || !validGoText(&m.Value) {
				return false
			}
		}
	}
	return true
}

// appendExactNumber writes an integer in the range of int64 or uint64 with all
// its digits. appendNumber writes the shortest digits, which name another
// integer above 2^53.
func appendExactNumber(out []byte, n float64) []byte {
	if n == math.Trunc(n) && n >= -(1<<63) && n < 1<<64 {
		if n < 0 {
			return strconv.AppendInt(out, int64(n), 10)
		}
		return strconv.AppendUint(out, uint64(n), 10)
	}
	return appendNumber(out, n)
}

// checkIntegers checks each integer in valid JSON. A float64 above 2^53 is
// written with its shortest digits, which are not its exact value, so those
// digits pass too.
func checkIntegers(text string) error {
	return scanJSONNumbers(text, exactInteger)
}

// checkRawJSONIntegers rejects any raw JSON integer literal (no decimal point
// or exponent) outside the IEEE 754 safe integer range (-(2^53 - 1) to 2^53 - 1).
func checkRawJSONIntegers(text string) error {
	return scanJSONNumbers(text, safeRawJSONInteger)
}

func scanJSONNumbers(text string, ok func(string) bool) error {
	for i := 0; i < len(text); {
		c := text[i]
		if c == '"' {
			i = quotedEnd(text, i)
			continue
		}
		if c != '-' && !isDigit(c) {
			i++
			continue
		}
		end := i + 1
		for end < len(text) && strings.IndexByte("0123456789+-.eE", text[end]) >= 0 {
			end++
		}
		if token := text[i:end]; !ok(token) {
			return inexactError()
		}
		i = end
	}
	return nil
}

const maxSafeJSONInt int64 = 1<<53 - 1

func safeRawJSONInteger(token string) bool {
	if len(token) < 16 || strings.ContainsAny(token, ".eE") {
		return true
	}
	n, err := strconv.ParseInt(token, 10, 64)
	return err == nil && n >= -maxSafeJSONInt && n <= maxSafeJSONInt
}

func exactInteger(token string) bool {
	if len(token) < 16 || strings.ContainsAny(token, ".eE") {
		return true
	}
	n, err := strconv.ParseFloat(token, 64)
	if err != nil || math.IsInf(n, 0) {
		return false
	}
	if strconv.FormatFloat(n, 'f', -1, 64) == token {
		return true
	}
	want, ok := new(big.Int).SetString(token, 10)
	got, _ := big.NewFloat(n).Int(nil)
	return ok && want.Cmp(got) == 0
}
