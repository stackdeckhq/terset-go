package terset

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

type testBase struct {
	ID int `json:"id"`
}

type testUser struct {
	testBase
	Name  string   `json:"name"`
	Email string   `json:"email,omitempty"`
	Score *float64 `json:"score"`
	skip  string
	Tags  []string `json:"tags"`
	Drop  string   `json:"-"`
}

func TestMarshalStructs(t *testing.T) {
	score := 1.5
	in := []testUser{
		{testBase{2}, "Ada", "", &score, "x", []string{"a"}, "x"},
		{testBase{1}, "Lin", "lin@example.com", nil, "", []string{}, ""},
	}
	text, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = `[{"id":2,"name":"Ada","score":1.5,"tags":["a"]},{"id":1,"name":"Lin","email":"lin@example.com","score":null,"tags":[]}]`
	got, err := DecodeJSON(text)
	if err != nil || string(got) != want {
		t.Errorf("field order: %s, %v", got, err)
	}
	fromJSON, err := EncodeJSON([]byte(want))
	if err != nil || fromJSON != text {
		t.Errorf("EncodeJSON %q, %v; Marshal %q", fromJSON, err, text)
	}
	var out []testUser
	if err := Unmarshal(text, &out); err != nil {
		t.Fatal(err)
	}
	in[0].skip, in[0].Drop = "", ""
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip:\n got %+v\nwant %+v", out, in)
	}
}

func TestMarshalIntegers(t *testing.T) {
	for _, v := range []any{
		int64(9007199254740991), int64(9007199254740992), int64(9007199254740994),
		int64(math.MinInt64), uint64(1 << 63), uint64(math.MaxUint64 - 2047),
		int64(-9007199254740992), 1e20, 123456789012345680000.0, 1e21, 5e-324,
		math.MaxFloat64, 9007199254740993.0, 0.1,
	} {
		text, err := Marshal(map[string]any{"n": v})
		if err != nil {
			t.Errorf("%v: %v", v, err)
			continue
		}
		var out struct{ N float64 }
		if err := Unmarshal(text, &out); err != nil {
			t.Errorf("%v: %v", v, err)
		}
		want, _ := json.Marshal(v)
		if n := mustParse(t, string(want)); !n.Equal(Number(out.N)) {
			t.Errorf("%v became %v", v, out.N)
		}
	}
	for _, v := range []any{
		int64(9007199254740993), int64(-9007199254740993), int64(math.MaxInt64), uint64(math.MaxUint64),
	} {
		if text, err := Marshal(map[string]any{"text 9007199254740993 \"": "1", "n": v}); !hasKind(err, ErrInvalidInput) {
			t.Errorf("%v: %q, %v", v, text, err)
		}
	}
	if _, err := Marshal(map[string]any{"id": "9007199254740993"}); err != nil {
		t.Errorf("digits in text: %v", err)
	}
}

func TestMarshalRejections(t *testing.T) {
	cycle := map[string]any{}
	cycle["self"] = cycle
	for name, v := range map[string]any{
		"negative zero": []float64{math.Copysign(0, -1)},
		"NaN":           []float64{math.NaN()},
		"infinity":      []float64{math.Inf(1)},
		"cycle":         cycle,
		"channel":       []any{make(chan int)},
		"nil":           nil,
		"string":        "text",
		"number":        3,
		"bool":          true,
	} {
		if text, err := Marshal(v); !hasKind(err, ErrInvalidInput) {
			t.Errorf("%s: %q, %v", name, text, err)
		}
	}
	if _, err := Marshal([]int{1}, EncodeOptions{}, EncodeOptions{}); !hasKind(err, ErrInvalidInput) {
		t.Errorf("two options: %v", err)
	}
}

func TestJSONHelpers(t *testing.T) {
	for _, text := range []string{
		`{"b":1,"a":{"2":"x","10":"y","z":null},"s":"\ud800"}`, `[]`, `{}`, `[[],{}]`,
	} {
		for _, o := range allEncodeOptions() {
			encoded, err := EncodeJSON([]byte(text), o)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := DecodeJSON(encoded); err != nil || string(got) != text {
				t.Errorf("%+v: %s became %s, %v", o, text, got, err)
			}
		}
	}
	for _, bad := range []string{"", "{", "[1,]", "[01]", "[+1]", "[0x1]", "[NaN]", "[1_0]", "{\"a\":1}x", "[\"\xff\"]", "'a'"} {
		if _, err := EncodeJSON([]byte(bad)); !hasKind(err, ErrSyntax) {
			t.Errorf("EncodeJSON(%q): %v", bad, err)
		}
	}
	for _, scalar := range []string{"1", "null", `"a"`, "[-0]", "[-0.0]"} {
		if _, err := EncodeJSON([]byte(scalar)); !hasKind(err, ErrInvalidInput) {
			t.Errorf("EncodeJSON(%s): %v", scalar, err)
		}
	}
	if _, err := DecodeJSON("not terset"); !hasKind(err, ErrSyntax) {
		t.Errorf("DecodeJSON: %v", err)
	}
	if err := Unmarshal("a: 1", nil); err == nil {
		t.Error("Unmarshal accepted a nil target")
	}
}

func TestValue(t *testing.T) {
	o := NewObject()
	for _, k := range []string{"b", "10", "a", "2", "4294967295", "01", "4294967294", "-1", "0"} {
		o.Set(k, Bool(true))
	}
	o.Set("b", Null())
	var keys []string
	for _, m := range o.Entries() {
		keys = append(keys, m.Key)
	}
	if got := strings.Join(keys, " "); got != "0 2 10 4294967294 b a 4294967295 01 -1" {
		t.Errorf("key order %s", got)
	}
	if v, ok := o.Get("b"); !ok || v.Kind() != KindNull {
		t.Error("Set did not replace b")
	}
	if !o.Delete("10") || o.Delete("10") || o.Len() != 8 {
		t.Error("Delete")
	}
	if _, ok := o.Get("4294967294"); !ok {
		t.Error("index lost after Delete")
	}
	if a, b := mustParse(t, `{"a":1,"b":2}`), mustParse(t, `{"b":2,"a":1}`); a.Equal(b) {
		t.Error("key order must count")
	}
}

func TestEncoderLimits(t *testing.T) {
	if _, err := Encode(nestedValue(String("leaf"), 501)); !hasKind(err, ErrDepthLimit) {
		t.Errorf("depth 501: %v", err)
	}
	deep := nestedValue(String("leaf"), 500)
	checkEveryOption(t, "depth 500", deep)
	inline := func(depth int) string {
		return "nested: " + strings.Repeat(`{"next":`, depth) + `"leaf"` + strings.Repeat("}", depth)
	}
	if _, err := Decode(inline(499)); err != nil {
		t.Errorf("inline depth 500: %v", err)
	}
	if _, err := Decode(inline(500)); err == nil {
		t.Error("inline depth 501 was accepted")
	}
	for _, v := range []Value{
		Null(), Bool(true), Number(1), String("hi"), Array(Number(math.Copysign(0, -1))),
		Array(Number(math.NaN())), Array(Number(math.Inf(-1))), Array(String("\xff")), object("\xc0", Null()),
	} {
		if _, err := Encode(v); !hasKind(err, ErrInvalidInput) {
			t.Errorf("%v: %v", v, err)
		}
	}
	for _, o := range []EncodeOptions{
		{Format: Format17, Profile: ProfileCompact}, {Format: "1.8"}, {Profile: "tiny"},
	} {
		if _, err := EncodeWith(Array(), o); !hasKind(err, ErrInvalidInput) {
			t.Errorf("%+v: %v", o, err)
		}
		if _, err := EncodeWithRules(Array(), o); !hasKind(err, ErrInvalidInput) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	for _, text := range []string{"a: \xff", "a: \xed\xa0\x80", "a: \xc0\xaf", "a: \xf4\x90\x80\x80", "\xff"} {
		if _, err := Decode(text); !hasKind(err, ErrSyntax) {
			t.Errorf("Decode(%q): %v", text, err)
		}
		if _, err := RulesFor(text); !hasKind(err, ErrSyntax) {
			t.Errorf("RulesFor(%q): %v", text, err)
		}
	}
}
