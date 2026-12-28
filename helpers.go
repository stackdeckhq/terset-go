package terset

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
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

// EncodeJSON encodes a JSON object or array. It keeps the key order.
func EncodeJSON(data []byte, opts ...EncodeOptions) (string, error) {
	o, err := oneOption(opts)
	if err != nil {
		return "", err
	}
	value, err := ParseJSON(data)
	if err != nil {
		return "", err
	}
	return EncodeWith(value, o)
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

// Marshal encodes any Go value that encoding/json can encode as an object or an
// array. It follows json struct tags and keeps the field order. It rejects an
// integer that binary64 cannot hold exactly, such as 9007199254740993, and
// negative zero.
func Marshal(v any, opts ...EncodeOptions) (string, error) {
	o, err := oneOption(opts)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", inputError(err.Error())
	}
	if err := checkIntegers(string(data)); err != nil {
		return "", err
	}
	value, err := ParseJSON(data)
	if err != nil {
		return "", err
	}
	return EncodeWith(value, o)
}

// Unmarshal decodes Terset text into dst, which follows the rules of
// json.Unmarshal.
func Unmarshal(text string, dst any) error {
	data, err := DecodeJSON(text)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// checkIntegers checks each integer in valid JSON. A float64 above 2^53 is
// written with its shortest digits, which are not its exact value, so those
// digits pass too.
func checkIntegers(text string) error {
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
		if token := text[i:end]; !exactInteger(token) {
			return inputError("Integers must be exactly representable as binary64 numbers.")
		}
		i = end
	}
	return nil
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
