package terset

import (
	"math"
	"sort"
)

// ValueKind is the JSON type of a Value.
type ValueKind int

const (
	// KindNull is JSON null. It is the kind of the zero Value.
	KindNull ValueKind = iota
	// KindBool is a JSON boolean.
	KindBool
	// KindNumber is a JSON number held as a binary64.
	KindNumber
	// KindString is a JSON string.
	KindString
	// KindArray is a JSON array.
	KindArray
	// KindObject is a JSON object with ordered members.
	KindObject
)

// String returns the JSON name of the kind.
func (k ValueKind) String() string {
	switch k {
	case KindNull:
		return "null"
	case KindBool:
		return "boolean"
	case KindNumber:
		return "number"
	case KindString:
		return "string"
	case KindArray:
		return "array"
	case KindObject:
		return "object"
	}
	return "invalid"
}

// Member is one key and value of an Object.
type Member struct {
	Key   string
	Value Value
}

const objectIndexThreshold = 16

// Object is a JSON object that keeps member order.
//
// Entries follow ECMAScript own-key order: canonical array-index keys
// ("0" to "4294967294") come first in numeric order, then every other key in
// insertion order. An Object is not safe for concurrent writes.
type Object struct {
	members []Member
	index   map[string]int
}

// NewObject returns an empty Object.
func NewObject() *Object { return &Object{} }

func (o *Object) find(key string) int {
	if o == nil {
		return -1
	}
	if o.index != nil {
		if i, ok := o.index[key]; ok {
			return i
		}
		return -1
	}
	for i := range o.members {
		if o.members[i].Key == key {
			return i
		}
	}
	return -1
}

func (o *Object) reindex() {
	o.index = nil
	if len(o.members) < objectIndexThreshold {
		return
	}
	o.index = make(map[string]int, len(o.members)*2)
	for i := range o.members {
		o.index[o.members[i].Key] = i
	}
}

// Set adds a member, or replaces the value of an existing key in place.
func (o *Object) Set(key string, val Value) {
	if i := o.find(key); i >= 0 {
		o.members[i].Value = val
		return
	}
	o.pushUnique(key, val)
}

// pushUnique appends a member the caller knows is new.
func (o *Object) pushUnique(key string, val Value) {
	o.members = append(o.members, Member{Key: key, Value: val})
	if o.index != nil {
		o.index[key] = len(o.members) - 1
	} else if len(o.members) >= objectIndexThreshold {
		o.reindex()
	}
}

// Get returns the value for key and whether the key exists.
func (o *Object) Get(key string) (Value, bool) {
	if i := o.find(key); i >= 0 {
		return o.members[i].Value, true
	}
	return Value{}, false
}

// lookup returns a pointer to the stored value, or nil. The pointer is valid
// until the next write to o.
func (o *Object) lookup(key string) *Value {
	if i := o.find(key); i >= 0 {
		return &o.members[i].Value
	}
	return nil
}

func (o *Object) has(key string) bool { return o.find(key) >= 0 }

// Delete removes key and reports whether it existed.
func (o *Object) Delete(key string) bool {
	i := o.find(key)
	if i < 0 {
		return false
	}
	o.members = append(o.members[:i:i], o.members[i+1:]...)
	o.reindex()
	return true
}

// Len returns the number of members.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.members)
}

// Entries returns a copy of the members in ECMAScript own-key order.
func (o *Object) Entries() []Member {
	return append([]Member(nil), o.ordered()...)
}

// ordered returns the members in own-key order. The result may alias the
// object, so callers must not change it.
func (o *Object) ordered() []Member {
	if o == nil {
		return nil
	}
	type indexed struct {
		n   uint32
		pos int
	}
	var indices []indexed
	for i := range o.members {
		if n, ok := parseArrayIndex(o.members[i].Key); ok {
			indices = append(indices, indexed{n, i})
		}
	}
	if len(indices) == 0 {
		return o.members
	}
	sort.Slice(indices, func(a, b int) bool { return indices[a].n < indices[b].n })
	out := make([]Member, 0, len(o.members))
	for _, ix := range indices {
		out = append(out, o.members[ix.pos])
	}
	for i := range o.members {
		if _, ok := parseArrayIndex(o.members[i].Key); !ok {
			out = append(out, o.members[i])
		}
	}
	return out
}

// Equal reports whether both objects hold equal members in the same order.
func (o *Object) Equal(other *Object) bool {
	if o.Len() != other.Len() {
		return false
	}
	a, b := o.ordered(), other.ordered()
	for i := range a {
		if a[i].Key != b[i].Key || !a[i].Value.Equal(b[i].Value) {
			return false
		}
	}
	return true
}

// parseArrayIndex reads a canonical JavaScript array-index key.
func parseArrayIndex(key string) (uint32, bool) {
	if len(key) == 0 || len(key) > 10 || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	var val uint64
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		val = val*10 + uint64(c-'0')
	}
	if val >= 4294967295 {
		return 0, false
	}
	return uint32(val), true
}

// Value is one JSON value. The zero Value is null.
//
// Strings are UTF-8. A lone UTF-16 surrogate, which JSON can write as an
// escape, is held as its three WTF-8 bytes (0xED 0xA0..0xBF 0x80..0xBF).
type Value struct {
	kind ValueKind
	b    bool
	n    float64
	s    string
	a    []Value
	o    *Object
}

// Null returns JSON null.
func Null() Value { return Value{} }

// Bool returns a JSON boolean.
func Bool(b bool) Value { return Value{kind: KindBool, b: b} }

// Number returns a JSON number. Encoders reject NaN, infinities and -0.
func Number(n float64) Value { return Value{kind: KindNumber, n: n} }

// String returns a JSON string.
func String(s string) Value { return Value{kind: KindString, s: s} }

// Array returns a JSON array of the items.
func Array(items ...Value) Value { return Value{kind: KindArray, a: items} }

// ObjectValue returns a JSON object. A nil object is an empty one.
func ObjectValue(o *Object) Value {
	if o == nil {
		o = NewObject()
	}
	return Value{kind: KindObject, o: o}
}

// Kind returns the JSON type.
func (v Value) Kind() ValueKind { return v.kind }

// BoolVal returns the boolean and whether v is one.
func (v Value) BoolVal() (bool, bool) { return v.b, v.kind == KindBool }

// NumberVal returns the number and whether v is one.
func (v Value) NumberVal() (float64, bool) { return v.n, v.kind == KindNumber }

// StringVal returns the string and whether v is one.
func (v Value) StringVal() (string, bool) { return v.s, v.kind == KindString }

// ArrayVal returns the items and whether v is an array. The slice is shared
// with v.
func (v Value) ArrayVal() ([]Value, bool) { return v.a, v.kind == KindArray }

// ObjectVal returns the object and whether v is one. The object is shared
// with v.
func (v Value) ObjectVal() (*Object, bool) { return v.o, v.kind == KindObject }

// Equal reports deep equality, member order included. -0 and 0 differ.
func (v Value) Equal(other Value) bool {
	if v.kind != other.kind {
		return false
	}
	switch v.kind {
	case KindBool:
		return v.b == other.b
	case KindNumber:
		return v.n == other.n && math.Signbit(v.n) == math.Signbit(other.n)
	case KindString:
		return v.s == other.s
	case KindArray:
		if len(v.a) != len(other.a) {
			return false
		}
		for i := range v.a {
			if !v.a[i].Equal(other.a[i]) {
				return false
			}
		}
		return true
	case KindObject:
		return v.o.Equal(other.o)
	}
	return true
}

// ToCompactJSON writes v as JSON.stringify would, so -0 becomes 0. It rejects
// NaN, infinities, invalid strings and nesting deeper than 500.
func (v Value) ToCompactJSON() (string, error) {
	if err := checkValue(&v, 0, ErrInvalidInput, false); err != nil {
		return "", err
	}
	return stringifyJSON(&v), nil
}

// clone copies containers so two rows never share one.
func (v *Value) clone() Value {
	switch v.kind {
	case KindArray:
		items := make([]Value, len(v.a))
		for i := range v.a {
			items[i] = v.a[i].clone()
		}
		return Value{kind: KindArray, a: items}
	case KindObject:
		o := &Object{members: make([]Member, len(v.o.members))}
		for i := range v.o.members {
			o.members[i] = Member{Key: v.o.members[i].Key, Value: v.o.members[i].Value.clone()}
		}
		o.reindex()
		return Value{kind: KindObject, o: o}
	}
	return *v
}

func (v *Value) isContainer() bool { return v.kind == KindArray || v.kind == KindObject }
