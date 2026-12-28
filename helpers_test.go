package terset

import (
	"encoding/json"
	"math"
	"reflect"
	"strconv"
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

// roundTrip marshals v and reads it back into a new T.
func roundTrip[T any](t *testing.T, v T) {
	t.Helper()
	text, err := Marshal([]T{v})
	if err != nil {
		t.Errorf("%T(%v): %v", v, v, err)
		return
	}
	var out []T
	if err := Unmarshal(text, &out); err != nil || !reflect.DeepEqual(out, []T{v}) {
		t.Errorf("%T(%v) became %v, %v", v, v, out, err)
	}
}

func TestLargeIntegersRoundTrip(t *testing.T) {
	for _, n := range []int64{1000000000000000128, -1000000000000000128, math.MinInt64, 1 << 53, 1<<62 + 1<<10} {
		roundTrip(t, n)
		roundTrip(t, float64(n))
	}
	for _, n := range []uint64{1 << 53, 1 << 63, math.MaxUint64 - 2047} {
		roundTrip(t, n)
		roundTrip(t, float64(n))
	}
	for _, n := range []float64{1e20, -1e20, 1 << 64, 123456789012345680000, 1e300} {
		roundTrip(t, n)
	}
	roundTrip(t, float32(1<<63))
	// DecodeJSON keeps the spelling of JSON.stringify.
	text, err := Marshal([]int64{1000000000000000128})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeJSON(text); err != nil || string(got) != "[1000000000000000100]" {
		t.Errorf("DecodeJSON: %s, %v", got, err)
	}
}

type valueJSON struct{ N int64 }

func (valueJSON) MarshalJSON() ([]byte, error) { return []byte(`"ok"`), nil }

type pointerJSON struct{ N int64 }

func (*pointerJSON) MarshalJSON() ([]byte, error) { return []byte(`"ok"`), nil }

type valueText struct{ s string }

func (v valueText) MarshalText() ([]byte, error) { return []byte(v.s), nil }

type countingText struct {
	calls int
}

func (c *countingText) MarshalText() ([]byte, error) {
	c.calls++
	return []byte("once"), nil
}

type diamondLeaf struct{ N int64 }
type diamondMid struct{ diamondLeaf }
type diamondLeft struct{ diamondMid }
type diamondRight struct{ diamondMid }
type diamondRoot struct {
	diamondLeft
	diamondRight
}

type directLeft struct{ diamondLeaf }
type directRight struct{ diamondLeaf }
type directDiamond struct {
	directLeft
	directRight
}

type bigBase struct {
	ID int64 `json:"id"`
}

type linked struct {
	N    int64
	Next *linked
}

func TestMarshalWalk(t *testing.T) {
	const lossy = int64(1000000000000000100)
	type named struct {
		N int64 `json:"n"`
	}
	n := lossy
	list := &linked{N: 1}
	list.Next = list
	slice := []any{nil}
	slice[0] = slice
	cases := map[string]any{
		"int64":                      []int64{lossy},
		"max int64":                  []int64{math.MaxInt64},
		"uint64":                     []uint64{1<<53 + 1},
		"max uint64":                 []uint64{math.MaxUint64},
		"array":                      [1]int64{lossy},
		"map":                        map[string]int64{"n": lossy},
		"interface":                  map[string]any{"n": []any{lossy}},
		"pointer":                    []*int64{&n},
		"struct":                     named{lossy},
		"embedded":                   struct{ bigBase }{bigBase{lossy}},
		"diamond embedded":           diamondRoot{diamondLeft{diamondMid{diamondLeaf{lossy}}}, diamondRight{diamondMid{diamondLeaf{1}}}},
		"embedded pointer":           struct{ *named }{&named{lossy}},
		"unaddressed pointer method": []any{pointerJSON{lossy}},
		"float32 negative zero":      []float32{float32(math.Copysign(0, -1))},
		"float32 NaN":                []float32{float32(math.NaN())},
		"pointer cycle":              list,
		"slice cycle":                slice,
	}
	if strconv.IntSize == 64 {
		wideInt := lossy
		wideUint := uint64(1<<53 + 1)
		cases["int"] = []int{int(wideInt)}
		cases["uintptr"] = []uintptr{uintptr(wideUint)}
	}
	for name, v := range cases {
		if text, err := Marshal(v); !hasKind(err, ErrInvalidInput) {
			t.Errorf("%s: %q, %v", name, text, err)
		}
	}

	shared := &linked{N: 1}
	type tagged struct {
		Text   int64  `json:"text,string"`
		Ptr    *int64 `json:"ptr,string"`
		Drop   int64  `json:"-"`
		hidden int64
	}
	for name, c := range map[string]struct {
		v    any
		want string
	}{
		"text and skipped fields": {tagged{lossy, &n, lossy, lossy}, `{"text":"1000000000000000100","ptr":"1000000000000000100"}`},
		"shadowed field": {struct {
			bigBase
			ID string `json:"id"`
		}{bigBase{lossy}, "x"}, `{"id":"x"}`},
		"ambiguous direct diamond": {directDiamond{directLeft{diamondLeaf{lossy}}, directRight{diamondLeaf{1}}}, `{}`},
		"nil embedded pointer": {struct {
			*bigBase
			A int
		}{A: 1}, `{"A":1}`},
		"value marshaler":   {[]any{valueJSON{lossy}, &valueJSON{lossy}, (*valueJSON)(nil)}, `["ok","ok",null]`},
		"pointer marshaler": {[]pointerJSON{{lossy}}, `["ok"]`},
		"text marshaler":    {[]any{valueText{"é"}, (*valueText)(nil)}, `["é",null]`},
		"integer map keys":  {map[int64]int{lossy: 1}, `{"1000000000000000100":1}`},
		"bytes":             {[][]byte{{0xff}}, `["/w=="]`},
		"shared pointer":    {[]*linked{shared, shared}, `[{"N":1,"Next":null},{"N":1,"Next":null}]`},
		"replacement rune":  {[]string{"\ufffd"}, "[\"\ufffd\"]"},
	} {
		text, err := Marshal(c.v)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got, err := DecodeJSON(text); err != nil || string(got) != c.want {
			t.Errorf("%s: %s, %v", name, got, err)
		}
	}
	counter := &countingText{}
	if text, err := Marshal([]*countingText{counter}); err != nil || text != `["once"]` || counter.calls != 1 {
		t.Errorf("MarshalText called %d times: %q, %v", counter.calls, text, err)
	}
}

func TestGoValuesNeedValidUTF8(t *testing.T) {
	for _, bad := range []string{"\xff", "a\xed\xa0\x80", "\xed\xb0\x80b"} {
		type tagged struct {
			S string `json:",string"`
		}
		for name, v := range map[string]any{
			"string": []string{bad}, "key": map[string]int{bad: 1}, "field": tagged{bad},
		} {
			if text, err := Marshal(v); !hasKind(err, ErrInvalidInput) {
				t.Errorf("Marshal %s %q: %q, %v", name, bad, text, err)
			}
		}
	}
	if text, err := Marshal([]json.RawMessage{json.RawMessage(`"\ud800"`)}); !hasKind(err, ErrInvalidInput) {
		t.Errorf("Marshal raw surrogate: %q, %v", text, err)
	}
	for _, data := range []string{`{"s":"\ud800"}`, `{"\udc00":1}`, `[["a\udfff"]]`} {
		text, err := EncodeJSON([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		var out any
		if err := Unmarshal(text, &out); !hasKind(err, ErrInvalidInput) || out != nil {
			t.Errorf("Unmarshal %s: %q, %v", data, out, err)
		}
	}
	roundTrip(t, "\ufffd 😀")
}

func TestHeaderValueDepth(t *testing.T) {
	// The value of a.b in a root row is at depth 3.
	for _, header := range []string{"a.b==%", "a.b=%\tc", "a?.b==%", "a?.b=%\tc", "a.b.c==%", "a==%"} {
		path, _, _ := strings.Cut(header, "=")
		for _, over := range []int{0, 1} {
			levels := maxJSONDepth - 2 - strings.Count(path, ".") + over
			list := strings.Repeat("[", levels) + "0" + strings.Repeat("]", levels)
			row := "\n"
			if strings.HasSuffix(header, "c") && strings.Contains(header, "\t") {
				row = "\n\t1"
			}
			text := "[3]\n" + strings.Replace(header, "%", list, 1) + strings.Repeat(row, 3)
			d := &parsedDocument{}
			err := d.readBody(text)
			if over == 1 {
				if !hasKind(err, ErrDepthLimit) {
					t.Errorf("%s: depth 501 gave %v", header, err)
				}
				if _, err := Decode(text); err == nil {
					t.Errorf("%s: Decode accepted depth 501", header)
				}
				if _, err := RulesFor(text); err == nil {
					t.Errorf("%s: RulesFor accepted depth 501", header)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: depth 500 gave %v", header, err)
				continue
			}
			if _, err := d.value.ToCompactJSON(); err != nil {
				t.Errorf("%s: %v", header, err)
			}
		}
	}
	// The encoder writes this table itself, so it is canonical.
	leaf := Number(0)
	for i := 0; i < maxJSONDepth-3; i++ {
		leaf = Array(leaf)
	}
	row := func() Value { return object("a", object("b", leaf)) }
	text, err := Encode(Array(row(), row(), row()))
	if err != nil || !strings.Contains(text, "a.b==") {
		t.Fatalf("no constant column: %.80q, %v", text, err)
	}
	v, err := Decode(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.ToCompactJSON(); err != nil {
		t.Error(err)
	}
	if _, err := RulesFor(text); err != nil {
		t.Error(err)
	}
	deeper := strings.Replace(strings.Replace(text, "==[", "==[[", 1), "]\n\n", "]]\n\n", 1)
	if _, err := Decode(deeper); !hasKind(err, ErrDepthLimit) {
		t.Errorf("Decode at depth 501: %v", err)
	}
	if _, err := RulesFor(deeper); !hasKind(err, ErrDepthLimit) {
		t.Errorf("RulesFor at depth 501: %v", err)
	}
}

func TestChildRowsDoNotShareCapacity(t *testing.T) {
	var parents []Value
	for i := 0; i < 3; i++ {
		var rows []Value
		for j := 0; j < 5; j++ {
			rows = append(rows, object("sku", Number(float64(10*i+j)), "quantity", Number(float64(j)), "warehouse", Number(7)))
		}
		parents = append(parents, object("id", String(string(rune('a'+i))), "kids", Array(rows...)))
	}
	doc := Array(parents...)
	kids := func(v Value, i int) []Value {
		rows, _ := v.ArrayVal()
		o, _ := rows[i].ObjectVal()
		list, _ := o.Get("kids")
		items, _ := list.ArrayVal()
		return items
	}
	for _, format := range []FormatVersion{Format15, Format16, Format17} {
		text, err := EncodeWith(doc, EncodeOptions{Format: format})
		if err != nil || !strings.Contains(text, "kids[]") {
			t.Fatalf("%s: no child table: %q, %v", format, text, err)
		}
		v, err := Decode(text)
		if err != nil {
			t.Fatal(err)
		}
		_ = append(kids(v, 0), Null())
		if !v.Equal(doc) {
			t.Errorf("%s: append to one parent changed another: %s", format, mustJSON(t, v))
		}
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

func TestEncodeJSONExactIntegersAndWithRules(t *testing.T) {
	for _, bad := range []string{
		`{"id":9007199254740992}`,
		`{"id":-9007199254740992}`,
		`{"id":9007199254740993}`,
		`{"id":-9007199254740993}`,
		`{"id":1000000000000000100}`,
		`{"id":1000000000000000128}`,
		`[9223372036854775807]`,
	} {
		if text, err := EncodeJSON([]byte(bad)); !hasKind(err, ErrInvalidInput) {
			t.Errorf("EncodeJSON(%s): %q, %v", bad, text, err)
		}
		if res, err := EncodeJSONWithRules([]byte(bad)); !hasKind(err, ErrInvalidInput) {
			t.Errorf("EncodeJSONWithRules(%s): %+v, %v", bad, res, err)
		}
	}
	for _, good := range []string{
		`{"id":9007199254740991}`,
		`{"id":-9007199254740991}`,
		`{"id":"9007199254740993"}`,
		`{"id":"1000000000000000128"}`,
		`[{"sku":"A-100","qty":2},{"sku":"B-220","qty":5}]`,
	} {
		text, err := EncodeJSON([]byte(good))
		if err != nil {
			t.Fatalf("EncodeJSON(%s): %v", good, err)
		}
		decoded, err := DecodeJSON(text)
		if err != nil {
			t.Fatalf("DecodeJSON(%s): %v", text, err)
		}
		reencoded, err := EncodeJSON(decoded)
		if err != nil || reencoded != text {
			t.Fatalf("EncodeJSON(DecodeJSON(%s)) = %q, %v (want %q)", good, reencoded, err, text)
		}
		rules, err := RulesFor(text)
		if err != nil {
			t.Fatalf("RulesFor(%s): %v", text, err)
		}
		res, err := EncodeJSONWithRules([]byte(good))
		if err != nil {
			t.Fatalf("EncodeJSONWithRules(%s): %v", good, err)
		}
		if res.Text != text || res.Rules != rules {
			t.Errorf("EncodeJSONWithRules(%s) = %+v, want {%q %q}", good, res, text, rules)
		}
	}

	type item struct {
		SKU string `json:"sku"`
		Qty int    `json:"qty"`
	}
	rows := []item{{"A-100", 2}, {"B-220", 5}}
	text, err := Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := RulesFor(text)
	if err != nil {
		t.Fatal(err)
	}
	res, err := MarshalWithRules(rows)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != text || res.Rules != rules {
		t.Errorf("MarshalWithRules = %+v, want {%q %q}", res, text, rules)
	}
	if _, err := MarshalWithRules([]int64{9007199254740993}); !hasKind(err, ErrInvalidInput) {
		t.Errorf("MarshalWithRules inexact int64: %v", err)
	}
}
