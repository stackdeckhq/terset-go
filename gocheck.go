package terset

import (
	"encoding"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

func inexactError() error {
	return inputError("Integers must be exactly representable as binary64 numbers.")
}

func goStringError() error {
	return inputError("Strings must be valid UTF-8 without lone surrogates.")
}

// container identifies a pointer, map or slice that is being walked.
type container struct {
	kind   reflect.Type
	addr   uintptr
	length int
}

// goChecker finds Go values that json.Marshal would change without an error: an
// integer that binary64 cannot hold and text that is not UTF-8. It visits what
// json.Marshal writes and leaves types it cannot write to json.Marshal.
type goChecker struct {
	active map[container]bool
	fields map[reflect.Type][]goField
}

func checkGoValue(v any) error {
	c := goChecker{active: map[container]bool{}, fields: map[reflect.Type][]goField{}}
	return c.value(reflect.ValueOf(v), false)
}

// implements reports whether json.Marshal calls a method of iface on v.
func implements(v reflect.Value, iface reflect.Type) bool {
	return v.Type().Implements(iface) || v.CanAddr() && reflect.PointerTo(v.Type()).Implements(iface)
}

// marshaledText checks the text of an encoding.TextMarshaler. json.Marshal
// reports an error of MarshalText itself.
func marshaledText(v reflect.Value) error {
	if !v.Type().Implements(textMarshalerType) {
		v = v.Addr()
	}
	if !v.CanInterface() {
		return nil
	}
	text, err := v.Interface().(encoding.TextMarshaler).MarshalText()
	if err == nil && !utf8.Valid(text) {
		return goStringError()
	}
	return nil
}

// value checks v. A quoted number has the string option, so it stays exact.
func (c *goChecker) value(v reflect.Value, quoted bool) error {
	for v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	if !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	if implements(v, jsonMarshalerType) {
		return nil
	}
	if implements(v, textMarshalerType) {
		return marshaledText(v)
	}
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if !quoted && !exactInt(v.Int()) {
			return inexactError()
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if !quoted && !exactUint(v.Uint()) {
			return inexactError()
		}
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if !quoted && (math.IsNaN(f) || math.IsInf(f, 0) || f == 0 && math.Signbit(f)) {
			return inputError("Numbers must be finite and must not be negative zero.")
		}
	case reflect.String:
		if !utf8.ValidString(v.String()) {
			return goStringError()
		}
	case reflect.Struct:
		return c.structFields(v)
	case reflect.Array:
		return c.items(v)
	case reflect.Pointer, reflect.Map, reflect.Slice:
		id := container{kind: v.Type(), addr: v.Pointer()}
		if v.Kind() == reflect.Slice {
			id.length = v.Len()
		}
		if c.active[id] {
			return inputError("Cyclic values cannot be encoded.")
		}
		c.active[id] = true
		defer delete(c.active, id)
		switch v.Kind() {
		case reflect.Pointer:
			return c.value(v.Elem(), quoted)
		case reflect.Map:
			return c.mapEntries(v)
		}
		return c.items(v)
	}
	return nil
}

func (c *goChecker) items(v reflect.Value) error {
	if v.Type().Elem().Kind() == reflect.Uint8 { // bytes hold nothing to check
		return nil
	}
	for i := 0; i < v.Len(); i++ {
		if err := c.value(v.Index(i), false); err != nil {
			return err
		}
	}
	return nil
}

// mapEntries checks keys as text: an integer key is written in quotes.
func (c *goChecker) mapEntries(v reflect.Value) error {
	for it := v.MapRange(); it.Next(); {
		key := it.Key()
		switch {
		case key.Kind() == reflect.String:
			if !utf8.ValidString(key.String()) {
				return goStringError()
			}
		case (key.Kind() == reflect.Pointer || key.Kind() == reflect.Interface) && key.IsNil():
		case key.Type().Implements(textMarshalerType):
			if err := marshaledText(key); err != nil {
				return err
			}
		}
		if err := c.value(it.Value(), false); err != nil {
			return err
		}
	}
	return nil
}

func (c *goChecker) structFields(v reflect.Value) error {
	t := v.Type()
	fields, ok := c.fields[t]
	if !ok {
		fields = jsonFields(t)
		c.fields[t] = fields
	}
next:
	for _, f := range fields {
		field := v
		for _, i := range f.index {
			if field.Kind() == reflect.Pointer {
				if field.IsNil() {
					continue next
				}
				field = field.Elem()
			}
			field = field.Field(i)
		}
		if err := c.value(field, f.quoted); err != nil {
			return err
		}
	}
	return nil
}

func exactInt(n int64) bool {
	f := float64(n)
	return n == math.MinInt64 || f < 1<<63 && int64(f) == n
}

func exactUint(n uint64) bool {
	f := float64(n)
	return f < 1<<64 && uint64(f) == n
}

// goField is one struct field that encoding/json writes.
type goField struct {
	index  []int
	quoted bool // has the string option
}

// jsonFields lists the fields that encoding/json writes for a struct type. A
// field hides deeper embedded fields of the same name. Of two at one depth, the
// one with a tag wins, and otherwise neither is written.
func jsonFields(root reflect.Type) []goField {
	type embedded struct {
		t     reflect.Type
		index []int
	}
	type candidate struct {
		field  goField
		tagged bool
	}
	var out []goField
	hidden, visited := map[string]bool{}, map[reflect.Type]bool{}
	for level := []embedded{{t: root}}; len(level) > 0; {
		var next []embedded
		var names []string
		found := map[string][]candidate{}
		for _, e := range level {
			if visited[e.t] {
				continue
			}
			for i := 0; i < e.t.NumField(); i++ {
				sf := e.t.Field(i)
				t := sf.Type
				if t.Kind() == reflect.Pointer && t.Name() == "" {
					t = t.Elem()
				}
				tag := sf.Tag.Get("json")
				if tag == "-" || !sf.IsExported() && !(sf.Anonymous && t.Kind() == reflect.Struct) {
					continue
				}
				name, options, _ := strings.Cut(tag, ",")
				if !validTagName(name) {
					name = ""
				}
				index := append(e.index[:len(e.index):len(e.index)], i)
				if name == "" && sf.Anonymous && t.Kind() == reflect.Struct {
					next = append(next, embedded{t, index})
					continue
				}
				tagged := name != ""
				if !tagged {
					name = sf.Name
				}
				if found[name] == nil {
					names = append(names, name)
				}
				quoted := strings.Contains(","+options+",", ",string,") && quotable(t.Kind())
				found[name] = append(found[name], candidate{goField{index, quoted}, tagged})
			}
		}
		for _, e := range level {
			visited[e.t] = true
		}
		for _, name := range names {
			if hidden[name] {
				continue
			}
			hidden[name] = true
			all := found[name]
			var tagged []candidate
			for _, f := range all {
				if f.tagged {
					tagged = append(tagged, f)
				}
			}
			if len(all) == 1 {
				out = append(out, all[0].field)
			} else if len(tagged) == 1 {
				out = append(out, tagged[0].field)
			}
		}
		level = next
	}
	return out
}

func quotable(k reflect.Kind) bool {
	return k >= reflect.Bool && k <= reflect.Float64 || k == reflect.String
}

func validTagName(name string) bool {
	for _, r := range name {
		if !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", r) && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return name != ""
}
