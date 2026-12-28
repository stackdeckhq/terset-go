package terset

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var allFormats = []FormatVersion{
	Format10, Format11, Format12, Format13, Format14, Format15, Format16, Format17,
}

// conformanceDir finds the shared suites in the main Terset repository. Outside
// CI the tests skip when they are missing; CI sets TERSET_CONFORMANCE_DIR.
func conformanceDir(t testing.TB) string {
	t.Helper()
	if dir := os.Getenv("TERSET_CONFORMANCE_DIR"); dir != "" {
		if _, err := os.Stat(filepath.Join(dir, "cases.json")); err != nil {
			t.Fatalf("TERSET_CONFORMANCE_DIR has no suites: %v", err)
		}
		return dir
	}
	dir := filepath.Join("..", "terset", "conformance")
	if _, err := os.Stat(filepath.Join(dir, "cases.json")); err != nil {
		t.Skip("set TERSET_CONFORMANCE_DIR to the conformance folder of stackdeckhq/terset")
	}
	return dir
}

func loadJSON(t testing.TB, path ...string) Value {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	v, err := ParseJSON(data)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Join(path...), err)
	}
	return v
}

// loadCases reads a suite and fails when it is empty.
func loadCases(t testing.TB, path ...string) []fixture {
	t.Helper()
	items, ok := loadJSON(t, path...).ArrayVal()
	if !ok || len(items) == 0 {
		t.Fatalf("%s has no cases", filepath.Join(path...))
	}
	out := make([]fixture, len(items))
	for i := range items {
		out[i] = fixture{t, items[i]}
	}
	return out
}

type fixture struct {
	t testing.TB
	v Value
}

func (f fixture) get(key string) (Value, bool) {
	o, ok := f.v.ObjectVal()
	if !ok {
		return Value{}, false
	}
	return o.Get(key)
}

func (f fixture) need(key string) Value {
	f.t.Helper()
	v, ok := f.get(key)
	if !ok {
		f.t.Fatalf("fixture has no %s", key)
	}
	return v
}

func (f fixture) str(key string) string {
	f.t.Helper()
	s, ok := f.need(key).StringVal()
	if !ok {
		f.t.Fatalf("fixture field %s is not a string", key)
	}
	return s
}

func (f fixture) num(key string) int {
	f.t.Helper()
	n, ok := f.need(key).NumberVal()
	if !ok {
		f.t.Fatalf("fixture field %s is not a number", key)
	}
	return int(n)
}

func object(pairs ...any) Value {
	o := NewObject()
	for i := 0; i < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1].(Value))
	}
	return ObjectValue(o)
}

func mustJSON(t testing.TB, v Value) string {
	t.Helper()
	s, err := v.ToCompactJSON()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustParse(t testing.TB, text string) Value {
	t.Helper()
	v, err := ParseJSON([]byte(text))
	if err != nil {
		t.Fatalf("ParseJSON(%q): %v", text, err)
	}
	return v
}

func nestedValue(leaf Value, depth int) Value {
	for i := 0; i < depth; i++ {
		leaf = object("next", leaf)
	}
	return leaf
}

func expandRecipe(t testing.TB, r fixture) (Value, string) {
	switch kind := r.str("kind"); kind {
	case "repeat-text":
		s := strings.Repeat(r.str("text"), r.num("count"))
		items := Array(object("id", String("1"), "name", String(s), "summary", String(s)))
		return object("items", items, "text", String(s)), "items: " + mustJSON(t, items) + "\ntext: " + s
	case "rows":
		n := r.num("count")
		lines := []string{"items[" + formatNumber(float64(n)) + "]:", "id\tname"}
		rows := make([]Value, n)
		for i := range rows {
			id := formatNumber(float64(i + 1))
			name := r.str("prefix") + formatNumber(float64(i)) + r.str("suffix")
			rows[i] = object("id", String(id), "name", String(name))
			lines = append(lines, id+"\t"+name)
		}
		return object("items", Array(rows...)), strings.Join(lines, "\n")
	case "depth":
		depth, leaf := r.num("depth"), String(r.str("leaf"))
		return object("nested", nestedValue(leaf, depth)),
			"nested: " + strings.Repeat(`{"next":`, depth) + mustJSON(t, leaf) + strings.Repeat("}", depth)
	default:
		t.Fatalf("unknown recipe %s", kind)
		return Value{}, ""
	}
}

func allEncodeOptions() []EncodeOptions {
	options := []EncodeOptions{{}, {Profile: ProfileCompact}, {Profile: ProfileReadable}}
	for _, f := range allFormats {
		options = append(options, EncodeOptions{Format: f})
	}
	return options
}

// checkEveryOption round-trips a value and compares EncodeWithRules with
// EncodeWith plus RulesFor.
func checkEveryOption(t testing.TB, label string, input Value) {
	t.Helper()
	for _, o := range allEncodeOptions() {
		text, err := EncodeWith(input, o)
		if err != nil {
			t.Fatalf("%s %+v: encode: %v", label, o, err)
		}
		rules, err := RulesFor(text)
		if err != nil {
			t.Fatalf("%s %+v: rules: %v\n%s", label, o, err, text)
		}
		both, err := EncodeWithRules(input, o)
		if err != nil {
			t.Fatalf("%s %+v: encode with rules: %v", label, o, err)
		}
		if both.Text != text || both.Rules != rules {
			t.Errorf("%s %+v: single pass differs\n got %q\nwant %q", label, o, both, EncodedWithRules{text, rules})
		}
		back, err := Decode(text)
		if err != nil {
			t.Fatalf("%s %+v: decode: %v\n%s", label, o, err, text)
		}
		if !back.Equal(input) {
			t.Errorf("%s %+v: value changed\n%s", label, o, text)
		}
	}
}

func suiteDir(format FormatVersion) string {
	if format == Format10 {
		return ""
	}
	return string(format)
}

func expectEncoded(t *testing.T, input Value, o EncodeOptions, want string) {
	t.Helper()
	got, err := EncodeWith(input, o)
	if err != nil {
		t.Fatalf("%+v: %v", o, err)
	}
	if got != want {
		t.Errorf("%+v:\n got %.600q\nwant %.600q", o, got, want)
	}
}

func TestConformance(t *testing.T) {
	dir := conformanceDir(t)
	for _, format := range allFormats {
		t.Run(string(format), func(t *testing.T) {
			suite := filepath.Join(dir, suiteDir(format))
			if got := (fixture{t, loadJSON(t, suite, "manifest.json")}).str("formatVersion"); got != string(format) {
				t.Fatalf("manifest has version %s", got)
			}
			for _, c := range loadCases(t, suite, "cases.json") {
				t.Run(c.str("name"), func(t *testing.T) {
					c.t = t
					var input Value
					var want string
					if recipe, ok := c.get("recipe"); ok {
						input, want = expandRecipe(t, fixture{t, recipe})
					} else {
						input, want = c.need("input"), c.str("encoded")
					}
					expectEncoded(t, input, EncodeOptions{Format: format}, want)
					switch format {
					case Format17:
						expectEncoded(t, input, EncodeOptions{}, want)
						expectEncoded(t, input, EncodeOptions{Profile: ProfileCompact}, want)
					case Format15:
						expectEncoded(t, input, EncodeOptions{Profile: ProfileReadable}, want)
					}
					older := map[string]FormatVersion{
						"encoded12": Format12, "encoded13": Format13, "encoded14": Format14,
					}
					for key, f := range older {
						if text, ok := c.get(key); ok {
							s, _ := text.StringVal()
							expectEncoded(t, input, EncodeOptions{Format: f}, s)
						}
					}
					got, err := Decode(want)
					if err != nil {
						t.Fatalf("decode: %v", err)
					}
					if !got.Equal(input) {
						t.Error("decoded value or key order differs")
					}
					checkEveryOption(t, "case", input)
				})
			}
			for i, item := range loadCases(t, suite, "rejections.json") {
				text, ok := item.v.StringVal()
				if !ok {
					text = item.str("text")
				}
				if _, err := Decode(text); err == nil {
					t.Errorf("rejection %d: Decode accepted %q", i, text)
				}
				if _, err := RulesFor(text); err == nil {
					t.Errorf("rejection %d: RulesFor accepted %q", i, text)
				}
			}
		})
	}
	t.Run("rejection errors", func(t *testing.T) {
		for _, c := range loadCases(t, dir, "rejection-errors.json") {
			_, err := Decode(c.str("text"))
			var typed *Error
			if !errors.As(err, &typed) {
				t.Errorf("%s: got %v", c.str("name"), err)
			} else if typed.Message != c.str("error") {
				t.Errorf("%s: got %q, want %q", c.str("name"), typed.Message, c.str("error"))
			}
		}
	})
}

func TestStaticRules(t *testing.T) {
	want, _ := loadJSON(t, conformanceDir(t), "static-rules.json").ObjectVal()
	if want.Len() != len(allFormats)+2 {
		t.Fatalf("static-rules.json has %d entries", want.Len())
	}
	for _, m := range want.Entries() {
		o := EncodeOptions{Format: FormatVersion(m.Key)}
		if m.Key == "compact" || m.Key == "readable" {
			o = EncodeOptions{Profile: EncodeProfile(m.Key)}
		}
		text, _ := m.Value.StringVal()
		if got := StaticRules(o); got != text {
			t.Errorf("%s:\n got %q\nwant %q", m.Key, got, text)
		}
		if m.Key == "compact" && StaticRules(EncodeOptions{}) != text {
			t.Error("the zero options must give the compact rules")
		}
	}
	bad := EncodeOptions{Format: Format17, Profile: ProfileCompact}
	if _, err := StaticRulesWith(bad); !hasKind(err, ErrInvalidInput) || StaticRules(bad) != "" {
		t.Errorf("format and profile together: %v", err)
	}
}

func TestRulesCases(t *testing.T) {
	path := filepath.Join(conformanceDir(t), "..", "packages", "terset", "tests")
	for _, c := range loadCases(t, path, "rules-cases.json") {
		got, err := RulesFor(c.str("text"))
		if err != nil {
			t.Errorf("%s: %v", c.str("name"), err)
			continue
		}
		if got != c.str("rules") {
			t.Errorf("%s:\n got %q\nwant %q", c.str("name"), got, c.str("rules"))
		}
		v, err := Decode(c.str("text"))
		if err != nil {
			t.Fatal(err)
		}
		checkEveryOption(t, c.str("name"), v)
	}
}

func hasKind(err error, kind ErrorKind) bool {
	var typed *Error
	return errors.As(err, &typed) && typed.Kind == kind
}

// Before format 1.7 the affix and sequence rules already count UTF-16 code
// units and allow lone surrogates in the inner text (SPEC.md, "Column
// modifiers"). The fixtures do not cover these inputs.
func TestOlderFormatTemplates(t *testing.T) {
	rows := func(cells ...string) Value {
		out := make([]Value, len(cells))
		for i, cell := range cells {
			out[i] = object("n", Number(float64(i*i)), "v", String(cell))
		}
		return Array(out...)
	}
	for _, c := range []struct {
		name  string
		input Value
		want  string
	}{
		{"lone surrogate inner", rows("https://a.b/\xed\xa0\x80", "https://a.b/x", "https://a.b/y", "https://a.b/z"),
			"[4]\nn\tv~https://a.b/*\n0\t\"\\ud800\"\n1\tx\n4\ty\n9\tz"},
		{"pairs in a shared middle", rows("a1😀😀b", "c2😀😀d", "e3😀😀f", "g4😀😀h"),
			"[4]\nn\tv\n0\ta1😀😀b\n1\tc2😀😀d\n4\te3😀😀f\n9\tg4😀😀h"},
		{"line break before a counter", rows("a long prefix\n1", "a long prefix\n2", "a long prefix\n3"),
			"[3]\nn\tv\n0\t\"a long prefix\\n1\"\n1\t\"a long prefix\\n2\"\n4\t\"a long prefix\\n3\""},
	} {
		got, err := EncodeWith(c.input, EncodeOptions{Format: Format16})
		if err != nil || got != c.want {
			t.Errorf("%s: %v\n got %q\nwant %q", c.name, err, got, c.want)
		}
		checkEveryOption(t, c.name, c.input)
	}
}
