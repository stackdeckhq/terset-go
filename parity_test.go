package terset

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

// repoDir finds the main Terset repository, which holds the JavaScript, Python
// and Rust packages.
func repoDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("TERSET_REPO_DIR")
	required := dir != ""
	if !required {
		dir = filepath.Join("..", "terset")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "packages", "terset-rs", "src", "lib.rs")); err != nil {
		if required {
			t.Fatalf("TERSET_REPO_DIR is not the Terset repository: %v", err)
		}
		t.Skip("set TERSET_REPO_DIR to a checkout of stackdeckhq/terset")
	}
	for _, tool := range []string{"node", "python3", "rustc"} {
		if _, err := exec.LookPath(tool); err != nil {
			if required {
				t.Fatal(err)
			}
			t.Skipf("%s is not installed", tool)
		}
	}
	return dir
}

func runTool(t *testing.T, stdin string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1", "NODE_NO_WARNINGS=1")
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v\n%.3000s", name, err, stderr.String())
	}
	return stdout.String()
}

type generator struct{ *rand.Rand }

func pick[T any](g generator, items []T) T { return items[g.Intn(len(items))] }

var fuzzNumbers = []float64{
	0, 1, -1, 10, 42, 0.1, -0.5, 1.5, 100, 1e20, 1e21, 1e-6, 1e-7, 5e-324, 1.7976931348623157e308,
	123456789012345680000, 9007199254740991, 9007199254740992, 4.35, 0.000001234, -1e-9, 2024, 1e300,
}

var fuzzWords = []string{
	"", " ", "a", "Ada", "true", "false", "null", "1", "-0", "007", "1e5", "a b", " lead", "trail ",
	"tab\there", "line\nbreak", "cr\rhere", "\"quoted\"", "back\\slash", "a=b", "a: b", "[2]", "@key", "END_ROWS",
	"---", "```", "ñandú", "資料", "😀", "\u2028", "\ufeff", "\u00a0", "\u0085", "\xed\xa0\x80", "x\xed\xb0\x80y",
	"{", "}", "{a:1}", "[]", "{}", "a,b", "x*y", "~", "?", "#", "~1", "2024-01-05", "2024-01-05T10:00:00Z",
	"https://example.com/a?b=c", "\u0301", "é", "e\u0301", "\x00", "\x7f", "<", ">", "\"", "'", "- a", "  a[]",
}

var fuzzKeys = []string{
	"id", "name", "status", "a", "b", "c", "a.b", "a b", "x/y", "@id", "2", "10", "0", "01", "4294967294",
	"4294967295", "", "ñ", "a[]", "a=b", "true", "null", "1.5", "\xed\xb0\x80", "a:b", "created_at", "-", "$x", "é",
}

func (g generator) scalar() Value {
	switch g.Intn(8) {
	case 0:
		return Null()
	case 1:
		return Bool(g.Intn(2) == 0)
	case 2:
		return Number(pick(g, fuzzNumbers))
	case 3:
		return Number(float64(g.Intn(2000) - 1000))
	case 4:
		for {
			n := math.Float64frombits(g.Uint64())
			if !math.IsNaN(n) && !math.IsInf(n, 0) && n != 0 {
				return Number(n)
			}
		}
	case 5:
		return String(pick(g, fuzzWords) + pick(g, []string{" ", "-", "/", "x"}) + pick(g, fuzzWords))
	}
	return String(pick(g, fuzzWords))
}

func (g generator) value(depth int) Value {
	if depth == 0 || g.Intn(3) == 0 {
		return g.scalar()
	}
	return g.container(depth)
}

func (g generator) container(depth int) Value {
	n := g.Intn(5)
	if g.Intn(2) == 0 {
		items := make([]Value, n)
		for i := range items {
			items[i] = g.value(depth - 1)
		}
		return Array(items...)
	}
	o := NewObject()
	for i := 0; i < n; i++ {
		o.Set(pick(g, fuzzKeys), g.value(depth-1))
	}
	return ObjectValue(o)
}

// column returns a function that makes the cells of one column. Each shape can
// trigger a different header modifier.
func (g generator) column() func(row int) (Value, bool) {
	always := func(f func(int) Value) func(int) (Value, bool) {
		return func(i int) (Value, bool) { return f(i), true }
	}
	start, step := g.Intn(50), g.Intn(9)-4
	word, number := pick(g, fuzzWords), pick(g, fuzzNumbers)
	prefix := pick(g, []string{"ORD-", "https://example.com/items/", "s3://bucket/", "user_", "資料-", "a=", "~"})
	suffix := pick(g, []string{"", ".json", "/view", " ms", "😀", "\"", "@example.com"})
	few := []Value{g.scalar(), g.scalar(), g.scalar()}
	constant := g.container(2)
	switch g.Intn(16) {
	case 0:
		return always(func(int) Value { return String(word) })
	case 1:
		return always(func(int) Value { return Number(number) })
	case 2:
		return always(func(i int) Value { return Number(float64(start + step*i)) })
	case 3:
		return always(func(i int) Value { return String(fmt.Sprintf("%s%0*d%s", prefix, 1+start%5, start+i, suffix)) })
	case 4:
		return always(func(int) Value { return String(prefix + pick(g, fuzzWords) + suffix) })
	case 5:
		return always(func(i int) Value {
			return String(fmt.Sprintf("%s%s/part-%03d%s", prefix, []string{"us", "eu", "ap"}[i%3], i, suffix))
		})
	case 6:
		return always(func(i int) Value {
			return String(fmt.Sprintf("2024-%02d-%02dT%02d:%02d:00%s", 1+i%12, 1+(start+i)%28, i%24, start%60, []string{"Z", ".000Z", "+02:00"}[start%3]))
		})
	case 7:
		return always(func(i int) Value { return String(fmt.Sprintf("2024-02-%02d", 1+(start+i)%29)) })
	case 8:
		return always(func(int) Value {
			if g.Intn(6) == 0 {
				return few[1]
			}
			return few[0]
		})
	case 9:
		return func(int) (Value, bool) { return g.scalar(), g.Intn(5) == 0 }
	case 10:
		return always(func(int) Value { return few[g.Intn(3)] })
	case 11:
		return always(func(int) Value { return constant })
	case 12:
		long := strings.Repeat(pick(g, []string{"the quick brown fox ", "déjà vu 資料 ", "error: timeout at "}), 1+g.Intn(8))
		return always(func(int) Value { return String(long + pick(g, []string{"a", "b", "c"})) })
	case 13: // child tables
		keys := []string{"sku", "qty", "note"}[:1+g.Intn(3)]
		return always(func(i int) Value {
			rows := make([]Value, 1+g.Intn(3))
			for r := range rows {
				o := NewObject()
				for _, k := range keys {
					o.Set(k, Number(float64(g.Intn(20))))
				}
				rows[r] = ObjectValue(o)
			}
			return Array(rows...)
		})
	case 14: // nested object
		return always(func(int) Value { return object("city", String(pick(g, fuzzWords)), "zip", Number(float64(g.Intn(99)))) })
	}
	return func(int) (Value, bool) { return g.scalar(), g.Intn(8) != 0 }
}

func (g generator) table() Value {
	columns := make([]func(int) (Value, bool), 1+g.Intn(5))
	names := make([]string, len(columns))
	for i := range columns {
		columns[i], names[i] = g.column(), pick(g, fuzzKeys)
		if g.Intn(2) == 0 {
			names[i] = []string{"id", "name", "status", "created_at", "total"}[i]
		}
	}
	rows := make([]Value, 1+g.Intn(14))
	for r := range rows {
		o := NewObject()
		for i, column := range columns {
			if v, ok := column(r); ok {
				o.Set(names[i], v)
			}
		}
		rows[r] = ObjectValue(o)
	}
	if g.Intn(4) == 0 { // keyed table
		o := NewObject()
		for i, row := range rows {
			o.Set(pick(g, []string{"k", "u-", ""})+formatNumber(float64(i)), row)
		}
		return ObjectValue(o)
	}
	return Array(rows...)
}

func (g generator) document() Value {
	switch g.Intn(5) {
	case 0:
		return g.container(4)
	case 1:
		o := NewObject()
		for i := 0; i < 1+g.Intn(3); i++ {
			o.Set(pick(g, fuzzKeys), g.table())
			o.Set(pick(g, fuzzKeys), g.value(2))
		}
		return ObjectValue(o)
	case 2:
		return object("service", object("section", object("records", g.table(), "version", Number(2))))
	}
	return g.table()
}

// mutate makes one or two small edits. Most results are no longer canonical.
func (g generator) mutate(text string) string {
	for n := 1 + g.Intn(2); n > 0; n-- {
		if g.Intn(3) == 0 {
			lines := strings.Split(text, "\n")
			i, j := g.Intn(len(lines)), g.Intn(len(lines))
			switch g.Intn(3) {
			case 0:
				lines[i], lines[j] = lines[j], lines[i]
			case 1:
				lines[i] = lines[j]
			case 2:
				lines = append(lines[:i], lines[i+1:]...)
			}
			text = strings.Join(lines, "\n")
			continue
		}
		runes := []rune(text)
		i := g.Intn(len(runes) + 1)
		extra := []rune(pick(g, []string{
			"\t", "\n", " ", "\"", "=", "*", "~", "?", ":", "[", "]", "{", "}", ",", "0", "1", "-", ".", "e", "@", "\r",
			"null", "\\", "\\u0061", "\u00a0", "  ", "+", "#", "a", "^", "|", "%", "/", "T", "Z",
		}))
		switch {
		case i == len(runes) || g.Intn(2) == 0:
			runes = append(runes[:i:i], append(extra, runes[i:]...)...)
		case g.Intn(2) == 0:
			runes = append(runes[:i:i], runes[i+1:]...)
		default:
			runes = append(runes[:i:i], append(extra, runes[i+1:]...)...)
		}
		text = string(runes)
	}
	return text
}

type tableCase struct {
	columns []WriteColumn
	options LogOptions
	records []Value
	compact bool
	answer  string
}

func (g generator) tableCase() tableCase {
	paths := []string{"id", "ok", "n", "addr.city", "addr.zip", "note"}
	g.Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
	c := tableCase{
		options: LogOptions{TrimTrailingTabs: g.Intn(2) == 0, ShortBooleans: g.Intn(2) == 0},
		compact: g.Intn(2) == 0,
	}
	cell := func(kind WriteColumnType) Value {
		switch kind {
		case ColumnNumber:
			return Number(pick(g, fuzzNumbers))
		case ColumnBoolean:
			return Bool(g.Intn(2) == 0)
		}
		return String(pick(g, fuzzWords))
	}
	for _, path := range paths[:1+g.Intn(len(paths))] {
		col := WriteColumn{Path: path, Type: pick(g, []WriteColumnType{ColumnString, ColumnString, ColumnNumber, ColumnBoolean})}
		col.Nullable = g.Intn(4) == 0
		if col.Type == ColumnString && g.Intn(3) == 0 {
			col.Prefix = pick(g, []string{"", "ORD-", "a*b", "x=y", " ", "ñ"})
			col.Suffix = pick(g, []string{"", ".json", "=", "\"", "\t"})
		}
		if g.Intn(3) == 0 {
			if v := cell(col.Type); v.kind != KindString || utf8.ValidString(v.s) {
				col.Default = &v
			}
		}
		c.columns = append(c.columns, col)
	}
	lines := ""
	for r := g.Intn(5); r > 0; r-- {
		record := NewObject()
		cells := make([]string, len(c.columns))
		for i, col := range c.columns {
			if g.Intn(6) == 0 && col.Default == nil {
				continue
			}
			v := cell(col.Type)
			if col.Nullable && g.Intn(3) == 0 {
				v = Null()
			}
			if g.Intn(40) == 0 {
				v = g.scalar()
			}
			cells[i] = stringifyJSON(&v)
			if v.kind == KindString {
				if g.Intn(2) == 0 && utf8.ValidString(v.s) {
					cells[i] = v.s
				}
				v = String(col.Prefix + v.s + col.Suffix)
			}
			if err := setPath(record, strings.Split(col.Path, "."), v); err != nil {
				panic(err)
			}
		}
		c.records = append(c.records, ObjectValue(record))
		lines += strings.Join(cells, "\t") + pick(g, []string{"\n", "\n", "\n", "\r\n"})
	}
	end := endLine
	if c.compact {
		end = compactEndLine
	}
	c.answer = lines + end + pick(g, []string{"", "\n", "\r\n", "\n\n"})
	if g.Intn(5) == 0 {
		c.answer = "```tsv\n" + c.answer + "\n```"
	}
	if g.Intn(3) == 0 {
		c.answer = g.mutate(c.answer)
	}
	return c
}

func columnsJSON(columns []WriteColumn) Value {
	out := make([]Value, len(columns))
	for i, c := range columns {
		o, _ := object("path", String(c.Path), "type", String(string(c.Type))).ObjectVal()
		if c.Nullable {
			o.Set("nullable", Bool(true))
		}
		if c.Prefix != "" {
			o.Set("prefix", String(c.Prefix))
		}
		if c.Suffix != "" {
			o.Set("suffix", String(c.Suffix))
		}
		if c.Default != nil {
			o.Set("default", *c.Default)
		}
		out[i] = ObjectValue(o)
	}
	return Array(out...)
}

// result is what every driver reports for one input. The rules, when given, may
// be empty text.
func result(v Value, err error, rules ...string) Value {
	if err != nil {
		if code := logCode(err); code != "" {
			return object("code", String(string(code)))
		}
		return object("code", String("error"))
	}
	if len(rules) == 0 {
		return object("value", v)
	}
	return object("value", v, "rules", String(rules[0]))
}

// inParallel runs f for each index below n on up to four goroutines.
func inParallel(n int, f func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < min(4, runtime.GOMAXPROCS(0)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				f(i)
			}
		}()
	}
	wg.Wait()
}

// encodeForParity returns one result per option, and edited copies of about
// half of the texts.
func encodeForParity(t *testing.T, g generator, v Value) (Value, []string) {
	var perOption []Value
	var edited []string
	for i, o := range allEncodeOptions() {
		text, err := EncodeWith(v, o)
		if err != nil {
			t.Errorf("%+v: %v", o, err)
			return Null(), nil
		}
		rules, err := RulesFor(text)
		if err != nil {
			t.Errorf("%+v: %v\n%.2000s", o, err, text)
		}
		both, err := EncodeWithRules(v, o)
		if err != nil {
			t.Errorf("%+v: %v", o, err)
		}
		if back, err := Decode(text); err != nil || !back.Equal(v) {
			t.Errorf("%+v: round trip failed: %v\n%.2000s", o, err, text)
		}
		if i > 0 { // the zero options repeat the compact profile
			perOption = append(perOption, Array(String(text), String(rules), String(both.Text), String(both.Rules)))
		}
		if g.Intn(2) == 0 {
			edited = append(edited, g.mutate(text))
		}
	}
	return Array(perOption...), edited
}

// splitWork shares the inputs of every section between shards by size, and
// returns the indices for each shard.
func splitWork(t *testing.T, inputs map[string][]Value, shards int) []map[string][]int {
	type item struct {
		key         string
		index, size int
	}
	var items []item
	for _, key := range paritySections {
		for i, v := range inputs[key] {
			items = append(items, item{key, i, len(mustJSON(t, v))})
		}
	}
	sort.SliceStable(items, func(a, b int) bool { return items[a].size > items[b].size })
	out := make([]map[string][]int, shards)
	load := make([]int, shards)
	for i := range out {
		out[i] = map[string][]int{}
	}
	for _, it := range items {
		least := 0
		for i := range load {
			if load[i] < load[least] {
				least = i
			}
		}
		load[least] += it.size
		out[least][it.key] = append(out[least][it.key], it.index)
	}
	return out
}

func TestParity(t *testing.T) {
	repo := repoDir(t)
	g := generator{rand.New(rand.NewSource(20260101))}

	var values, texts, logs, logTexts, answers []Value
	values = append(values,
		Array(), object(), Array(Array()), Array(object()), object("", String("")),
		nestedValue(String("底"), 60),
		mustParse(t, `[{"a.b":1,"@key":"x"},{"a.b":2}]`),
	)
	for i := 0; i < 1500; i++ {
		values = append(values, g.document())
	}
	datasets, _ := loadJSON(t, filepath.Join(repo, "bench", "data", "datasets.json")).ArrayVal()
	if len(datasets) == 0 {
		t.Fatal("no benchmark datasets")
	}
	for _, item := range datasets {
		values = append(values, fixture{t, item}.need("data"))
	}
	for _, name := range []string{"nws-gridpoint-lwx-97-71.json", "usgs-earthquakes-all-day.geojson"} {
		values = append(values, loadJSON(t, repo, "bench", "data", "real", name))
	}
	accepted := 0
	want := map[string][]Value{"values": make([]Value, len(values))}
	edited := make([][]string, len(values))
	inParallel(len(values), func(i int) {
		// Each value has its own seed, so the order of the work is irrelevant.
		want["values"][i], edited[i] = encodeForParity(t, generator{rand.New(rand.NewSource(int64(i)))}, values[i])
	})
	for _, list := range edited {
		for _, text := range list {
			texts = append(texts, String(text))
		}
	}
	want["texts"] = make([]Value, len(texts))
	inParallel(len(texts), func(i int) {
		v, err := Decode(texts[i].s)
		rules, err2 := RulesFor(texts[i].s)
		if (err == nil) != (err2 == nil) {
			t.Errorf("Decode %v, RulesFor %v\n%s", err, err2, texts[i].s)
		}
		want["texts"][i] = result(v, err, rules)
	})
	for _, r := range want["texts"] {
		if _, ok := r.o.Get("value"); ok {
			accepted++
		}
	}
	for i := 0; i < 2000; i++ {
		c := g.tableCase()
		logs = append(logs, object("columns", columnsJSON(c.columns), "records", Array(c.records...), "options",
			object("trimTrailingTabs", Bool(c.options.TrimTrailingTabs), "shortBooleans", Bool(c.options.ShortBooleans))))
		log, err := CreateLog(c.columns, &c.options)
		if err != nil {
			t.Fatal(err)
		}
		log, err = AppendLog(log, c.records)
		want["logs"] = append(want["logs"], result(String(log), err))
		if err == nil {
			if g.Intn(4) > 0 {
				log = g.mutate(log)
			}
			logTexts = append(logTexts, String(log))
			parsed, err := ReadLog(log)
			if err != nil {
				want["logTexts"] = append(want["logTexts"], result(Value{}, err))
			} else {
				rules, err := LogRulesFor(log)
				want["logTexts"] = append(want["logTexts"], result(recordValues(parsed.Records), err, rules))
			}
		}
		answers = append(answers, object("columns", columnsJSON(c.columns), "compact", Bool(c.compact), "text", String(c.answer)))
		opts := &WriteOptions{Compact: c.compact}
		prompt, err := WritePrompt(c.columns, opts)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := ReadRows(c.answer, c.columns, opts)
		streamed, err2 := scanEveryWay(t, c.answer, c.columns, opts)
		if (err == nil) != (err2 == nil) || err == nil && !recordValues(rows).Equal(recordValues(streamed)) {
			t.Errorf("ReadRows %v, RowScanner %v\n%q", err, err2, c.answer)
		}
		want["answers"] = append(want["answers"], Array(result(String(prompt), nil), result(recordValues(rows), err)))
	}

	inputs := map[string][]Value{"values": values, "texts": texts, "logs": logs, "logTexts": logTexts, "answers": answers}
	t.Logf("%d values in %d options, %d edited texts (%d still valid), %d logs, %d edited logs, %d answers",
		len(values), len(allEncodeOptions())-1, len(texts), accepted, len(logs), len(logTexts), len(answers))

	for _, l := range []struct {
		name   string
		shards int // Python is slow, so it runs as several processes
		known  func(section string, input, got, want Value) bool
	}{{"JavaScript", 1, nil}, {"Python", 5, knownPythonGap}, {"Rust", 1, knownRustGap}} {
		command := driverCommand(t, repo, l.name)
		for shard, indices := range splitWork(t, inputs, l.shards) {
			t.Run(fmt.Sprintf("%s/%d", l.name, shard), func(t *testing.T) {
				t.Parallel()
				compareShard(t, inputs, want, l.name, command, indices, l.known)
			})
		}
	}
}

// driverCommand returns the command that runs the driver of one language.
func driverCommand(t *testing.T, repo, language string) []string {
	t.Helper()
	switch language {
	case "JavaScript":
		return []string{"node", "testdata/parity/driver.mjs", repo}
	case "Python":
		return []string{"python3", "testdata/parity/driver.py", repo}
	}
	dir := t.TempDir()
	lib, bin := filepath.Join(dir, "libterset.rlib"), filepath.Join(dir, "driver")
	runTool(t, "", "rustc", "--edition=2021", "-O", "-Awarnings", "--crate-type=lib", "--crate-name=terset",
		"-o", lib, filepath.Join(repo, "packages", "terset-rs", "src", "lib.rs"))
	runTool(t, "", "rustc", "--edition=2021", "-Awarnings", "--extern", "terset="+lib,
		"-o", bin, "testdata/parity/driver.rs")
	return []string{bin}
}

// driverAnswers holds each driver's output by language and request. With -count, the
// Go side runs again while an unchanged request is not asked twice.
var driverAnswers sync.Map

var paritySections = []string{"values", "texts", "logs", "logTexts", "answers"}

func compareShard(t *testing.T, inputs, want map[string][]Value, language string, command []string, indices map[string][]int, known func(section string, input, got, want Value) bool) {
	request := NewObject()
	for _, key := range paritySections {
		var part []Value
		for _, i := range indices[key] {
			part = append(part, inputs[key][i])
		}
		request.Set(key, Array(part...))
	}
	text := mustJSON(t, ObjectValue(request))
	key := language + "\n" + text
	output, ok := driverAnswers.Load(key)
	if !ok {
		output = runTool(t, text, command[0], command[1:]...)
		driverAnswers.Store(key, output)
	}
	got, _ := mustParse(t, output.(string)).ObjectVal()
	if rules, _ := got.Get("rules"); !rules.Equal(String(RULES)) {
		t.Error("RULES differs")
	}
	for _, key := range paritySections {
		section, _ := got.Get(key)
		items, _ := section.ArrayVal()
		asked, _ := request.Get(key)
		if n := len(asked.a); len(items) != n || n == 0 {
			t.Fatalf("%s: %d results, want %d", key, len(items), n)
		}
		bad, gaps := 0, 0
		for n, item := range items {
			i := indices[key][n]
			if item.Equal(want[key][i]) {
				continue
			}
			input, a, b := mustJSON(t, inputs[key][i]), mustJSON(t, want[key][i]), mustJSON(t, item)
			if known != nil && known(key, inputs[key][i], item, want[key][i]) {
				gaps++
				continue
			}
			at := 0
			for at < len(a) && at < len(b) && a[at] == b[at] {
				at++
			}
			at = max(0, at-120)
			if bad++; bad <= 3 {
				t.Errorf("%s %d\n   input %.500s\n      Go %.300s\n   other %.300s", key, i, input, a[at:], b[at:])
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of %d differ", key, bad, len(items))
		}
		if gaps > 0 {
			t.Logf("%s: %d of %d differ through a known defect of the other package", key, gaps, len(items))
		}
	}
}

var (
	decimalToken  = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?`)
	oldAffixText  = regexp.MustCompile(`\\u[dD][89a-fA-F]|\\[nr]|[\x{2028}\x{2029}\x{10000}-\x{10FFFF}]`)
	numberDefault = regexp.MustCompile(`"type":"number"[^}]*"default":`)
	blankNumber   = regexp.MustCompile(`(blank=)-?[0-9][-+.e0-9]*`)
)

// knownRustGap accepts two defects of terset-rs 0.11.1, where Go, JavaScript,
// Python and SPEC.md agree. It compares each option on its own, and accepts only
// these differences:
//
//   - A number exactly halfway between two shortest decimals is rounded up, not
//     to even. Everything else in the text and its rules must match. Rust also
//     rejects a text with the even digit; those texts are pinned.
//   - Format 1.6 skips some templates when a cell holds a surrogate, a pair or a
//     line break. The Rust text must still read as the input, its rules must
//     belong to it, and the exact output is pinned.
//
// The pins are in testdata/parity/rust_gaps.txt.
func knownRustGap(section string, input, got, want Value) bool {
	if section == "texts" {
		_, valid := want.o.Get("value")
		return valid && got.Equal(object("code", String("error"))) &&
			slicesAny(decimalToken.FindAllString(input.s, -1), isEvenTie) && rustGapPinned(section, input, got, want)
	}
	if section != "values" || len(got.a) != len(want.a) {
		return false
	}
	for i := range want.a {
		g, w := got.a[i], want.a[i]
		if g.Equal(w) || roundsTiesUp(input, g, w) {
			continue
		}
		format16 := allEncodeOptions()[i+1].Format == "1.6"
		if !format16 || !losesTemplates(input, g) || !rustGapPinned("1.6", input, g, w) {
			return false
		}
	}
	return true
}

func slicesAny(items []string, ok func(string) bool) bool {
	for _, item := range items {
		if ok(item) {
			return true
		}
	}
	return false
}

// roundsTiesUp reports whether two results of one option differ only in numeric
// ties (even in want, one higher in got) while decoding to the exact same input.
func roundsTiesUp(input, got, want Value) bool {
	if len(got.a) != len(want.a) || len(got.a) < 2 {
		return false
	}
	d, err := readDocument(got.a[0].s)
	if err != nil || !d.value.Equal(input) || d.rules(false) != got.a[1].s {
		return false
	}
	for i := range want.a {
		g, w := got.a[i].s, want.a[i].s
		if decimalToken.ReplaceAllString(g, "#") != decimalToken.ReplaceAllString(w, "#") {
			return false
		}
		up := decimalToken.FindAllString(g, -1)
		for n, even := range decimalToken.FindAllString(w, -1) {
			if up[n] != even && !(isEvenTie(even) && up[n] == nextDecimal(even)) {
				return false
			}
		}
	}
	return true
}

// nextDecimal adds one to the last digit of the mantissa, which is even.
func nextDecimal(token string) string {
	mantissa, exponent := token, ""
	if at := strings.IndexAny(token, "eE"); at >= 0 {
		mantissa, exponent = token[:at], token[at:]
	}
	last := len(mantissa) - 1
	return mantissa[:last] + string(rune(mantissa[last]+1)) + exponent
}

// isEvenTie reports whether the double that token names is exactly halfway
// between token, whose last digit is even, and the next decimal.
func isEvenTie(token string) bool {
	mantissa := strings.FieldsFunc(token, func(r rune) bool { return r == 'e' || r == 'E' })[0]
	if (mantissa[len(mantissa)-1]-'0')%2 != 0 {
		return false
	}
	f, err := strconv.ParseFloat(token, 64)
	if err != nil {
		return false
	}
	even, _ := new(big.Rat).SetString(token)
	next, _ := new(big.Rat).SetString(nextDecimal(token))
	exact := new(big.Rat).SetFloat64(f)
	return even.Add(even, next).Cmp(exact.Add(exact, exact)) == 0
}

// losesTemplates reports whether got is a valid result for the input, which
// holds text that terset-rs 0.11.1 leaves out of format 1.6 templates.
func losesTemplates(input, got Value) bool {
	if len(got.a) != 4 || !got.a[0].Equal(got.a[2]) || !got.a[1].Equal(got.a[3]) {
		return false
	}
	// Decode would reject the text, because Go spells it in another way.
	d, err := readDocument(got.a[0].s)
	return err == nil && d.value.Equal(input) && d.rules(false) == got.a[1].s && oldAffixText.MatchString(compactJSON(input))
}

// rustGapPins holds one line per known output: a section or format, and the hash
// of the input, the Go result and the Rust result.
var rustGapPins = sync.OnceValue(func() map[string]bool {
	data, err := os.ReadFile("testdata/parity/rust_gaps.txt")
	if err != nil {
		panic(err)
	}
	pins := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && line[0] != '#' {
			pins[strings.TrimSpace(line)] = true
		}
	}
	return pins
})

func rustGapPinned(where string, input, got, want Value) bool {
	sum := sha256.Sum256([]byte(compactJSON(Array(input, want, got))))
	return rustGapPins()[fmt.Sprintf("%s %x", where, sum[:12])]
}

// knownPythonGap accepts one defect of the Python package 0.11.1: writePrompt
// spells a number default as Python does (100.0, 1e-07), not as JSON does.
func knownPythonGap(section string, input, got, want Value) bool {
	a, errA := got.ToCompactJSON()
	b, errB := want.ToCompactJSON()
	return errA == nil && errB == nil && section == "answers" && numberDefault.MatchString(compactJSON(input)) &&
		blankNumber.ReplaceAllString(a, "$1") == blankNumber.ReplaceAllString(b, "$1")
}

func compactJSON(v Value) string {
	text, err := v.ToCompactJSON()
	if err != nil {
		panic(err)
	}
	return text
}

// The Rust exemption must not hide another defect behind an input that also
// triggers a known one.
func TestRustGapIsNarrow(t *testing.T) {
	const tie = "211975089538685.62"
	results := func(input Value) []Value {
		all, _ := encodeForParity(t, generator{rand.New(rand.NewSource(1))}, input)
		return all.a
	}
	// change edits the text of one option, and nothing else.
	change := func(all []Value, option int, edit func(string) string) Value {
		out := append([]Value(nil), all...)
		one := append([]Value(nil), out[option].a...)
		text := edit(one[0].s)
		if text == one[0].s {
			t.Fatalf("option %d: the edit changed nothing", option)
		}
		one[0], one[2] = String(text), String(text)
		out[option] = Array(one...)
		return Array(out...)
	}
	extra := func(s string) string { return s + "x" }

	decimal := mustParse(t, `[{"a":`+tie+`,"b":"x"},{"a":0.5,"b":"y"}]`)
	want := results(decimal)
	roundedUp := func(s string) string { return strings.ReplaceAll(s, tie, "211975089538685.63") }
	for option := range want {
		if !knownRustGap("values", decimal, change(want, option, roundedUp), Array(want...)) {
			t.Errorf("option %d: the decimal tie is not accepted", option)
		}
		if knownRustGap("values", decimal, change(want, option, extra), Array(want...)) {
			t.Errorf("option %d: a tie in the input hides another difference", option)
		}
		notTie := func(s string) string { return strings.ReplaceAll(s, "0.5", "0.6") }
		if knownRustGap("values", decimal, change(want, option, notTie), Array(want...)) {
			t.Errorf("option %d: a tie in the input hides a wrong number", option)
		}
	}
	if knownRustGap("texts", String("a: "+tie), object("code", String("error")), object("value", object("a", Number(1)))) {
		t.Error("a tie in a text hides an unknown rejection")
	}

	stringTie := mustParse(t, `[{"a":"`+tie+`","b":"x"},{"a":"0.5","b":"y"}]`)
	stringWant := results(stringTie)
	for option := range stringWant {
		if knownRustGap("values", stringTie, change(stringWant, option, roundedUp), Array(stringWant...)) {
			t.Errorf("option %d: string corruption matched decimal tie exemption", option)
		}
	}

	surrogate := mustParse(t, `[{"a":"x\ud800","b":1},{"a":"line\nbreak","b":2}]`)
	want = results(surrogate)
	for option := range want {
		if knownRustGap("values", surrogate, change(want, option, extra), Array(want...)) {
			t.Errorf("option %d: a surrogate in the input hides another difference", option)
		}
		// Lossless, but not an output that terset-rs 0.11.1 is known to give.
		spaced := func(string) string { return " " + compactJSON(surrogate) }
		if knownRustGap("values", surrogate, change(want, option, spaced), Array(want...)) {
			t.Errorf("option %d: a surrogate in the input hides an unknown spelling", option)
		}
	}
}
