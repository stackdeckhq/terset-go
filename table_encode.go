package terset

import (
	"math"
	"sort"
	"strings"
)

const minMixedSavings = 256

type legacyFormat int

const (
	legacy10 legacyFormat = iota
	legacy11
	legacy12
	legacy13
	legacy14
)

// compactStats reports what a compact encoding used.
type compactStats struct {
	used    bool // the text needs Format 1.6 or later
	saved   int  // bytes saved by leaving out constant cells
	profile compactProfile
}

type tableText struct {
	bytes int
	text  string
}

type tableOptions struct {
	format    legacyFormat
	entryKeys []string // keys of a keyed table, empty otherwise
	maxBytes  int
	writeCell func(*Value) string
	singleton bool // allow one row
	compact   bool
	skip      map[string]bool // fields that take no modifier
	stats     *compactStats
}

type tablePlan struct {
	headings     []string
	named        bool
	rows         []string
	breakRows    map[int]bool
	splitBytes   int   // -1 when unset
	active       []int // cell position of each column, -1 when hoisted
	trimTrailing bool
}

type column struct {
	path     []string
	values   []columnValue // ascending rows
	nullable int           // index of the nullable parent segment, or -1
	sparse   bool          // flattened from objects with differing keys
}

func (c *column) at(row int) *Value {
	i := sort.Search(len(c.values), func(i int) bool { return c.values[i].row >= row })
	if i < len(c.values) && c.values[i].row == row {
		return c.values[i].val
	}
	return nil
}

// liveOutside reports whether a row outside skip has a value.
func (c *column) liveOutside(skip map[int]bool) bool {
	for _, v := range c.values {
		if !skip[v.row] {
			return true
		}
	}
	return false
}

func allSimpleSegments(path []string) bool {
	for _, s := range path {
		if !isSimpleSegment(s) {
			return false
		}
	}
	return true
}

func sameKeys(keys []string, members []Member) bool {
	if len(keys) != len(members) {
		return false
	}
	for i := range keys {
		if keys[i] != members[i].Key {
			return false
		}
	}
	return true
}

var nullValue = Null()

// flatten splits a column of objects into one column per nested field.
func flatten(col column, minPresent int, allowNullable bool) []column {
	whole := []column{col}
	if len(col.values) < minPresent || len(col.path) >= maxHeaderSegments || !allSimpleSegments(col.path) {
		return whole
	}
	var keys []string
	var objects []*Object
	hasNull, uniform := false, true
	for _, v := range col.values {
		if v.val.kind == KindNull && allowNullable {
			hasNull = true
			continue
		}
		if v.val.kind != KindObject || v.val.o.Len() == 0 {
			return whole
		}
		members := v.val.o.ordered()
		if objects == nil {
			for _, m := range members {
				keys = append(keys, m.Key)
			}
		} else if uniform && !sameKeys(keys, members) {
			if !allowNullable {
				return whole
			}
			uniform = false
		}
		objects = append(objects, v.val.o)
	}
	if len(objects) == 0 || !allSimpleSegments(keys) || len(objects) < minPresent {
		return whole
	}
	if !uniform {
		if len(objects) < 3 {
			return whole
		}
		if keys = headerOrder(objects); len(keys) == 0 || !allSimpleSegments(keys) {
			return whole
		}
	}
	nullable := col.nullable
	if hasNull {
		if nullable >= 0 {
			return whole
		}
		for _, o := range objects {
			if v := o.lookup(keys[0]); v != nil && v.kind == KindNull {
				return whole
			}
		}
		nullable = len(col.path) - 1
	}
	var out []column
	for i, key := range keys {
		child := column{
			path:     append(append(make([]string, 0, len(col.path)+1), col.path...), key),
			nullable: -1,
			sparse:   !uniform || col.sparse,
		}
		if i == 0 {
			child.nullable = nullable
		}
		for _, v := range col.values {
			if v.val.kind == KindNull {
				if i == 0 {
					child.values = append(child.values, columnValue{v.row, &nullValue})
				}
			} else if field := v.val.o.lookup(key); field != nil {
				child.values = append(child.values, columnValue{v.row, field})
			}
		}
		out = append(out, flatten(child, minPresent, allowNullable && !hasNull)...)
	}
	return out
}

func (c *column) heading(typedID bool) string {
	if len(c.path) > 1 {
		var b strings.Builder
		for i, segment := range c.path {
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(segment)
			if c.nullable == i {
				b.WriteByte('?')
			}
		}
		return b.String()
	}
	field := c.path[0]
	if typedID || strings.IndexByte(field, '.') >= 0 {
		return quoteJSON(field)
	}
	return keyText(field)
}

func positionalCell(v *Value, id, lone bool, writeCell func(*Value) string) string {
	if v.kind == KindString && (id || lone) && validUTF8(v.s) {
		if id {
			return v.s
		}
		if isEntryLookalike(v.s) {
			return quoteJSON(v.s)
		}
	}
	return writeCell(v)
}

func namedKey(field string) string {
	if isSimpleSegment(field) {
		return field
	}
	return quoteJSON(field)
}

func sum(values []int) int {
	n := 0
	for _, v := range values {
		n += v
	}
	return n
}

// sparseSplit picks how many fields become columns. The rest are written as
// name=value.
func sparseSplit(rows []*Object, groups [][]column, values [][]columnValue, fields []string,
	firstSparse int, ids, loneIDs bool, opts *tableOptions) (split, size int) {
	keyed := len(opts.entryKeys) > 0
	base := -1
	if keyed {
		base = len("@key")
		for _, k := range opts.entryKeys {
			base += 1 + len(k)
		}
	}
	emptyRows := 0
	if !keyed && firstSparse == 0 {
		for _, row := range rows {
			if row.Len() == 0 {
				emptyRows++
			}
		}
	}
	named := make([]int, 0, len(fields)-firstSparse)
	for i, field := range fields[firstSparse:] {
		nameBytes := len(namedKey(field)) + 2
		bytes := 0
		for _, v := range values[firstSparse+i] {
			bytes += nameBytes + len(opts.writeCell(v.val))
		}
		named = append(named, bytes)
	}
	columnBytes := func(c *column, leading, rawID, lone bool) int {
		typedID := leading && !keyed && c.path[0] == "id" && !rawID
		bytes := 1 + len(c.heading(typedID)) + len(rows)
		for _, v := range c.values {
			bytes += len(positionalCell(v.val, rawID, lone, opts.writeCell))
		}
		return bytes
	}
	position := make([]int, len(groups))
	for g := range groups {
		for c := range groups[g] {
			leading := g == 0 && c == 0
			position[g] += columnBytes(&groups[g][c], leading, leading && ids, false)
		}
	}
	loneAdjustment := 0
	if !keyed && len(groups[0]) == 1 && firstSparse <= 1 {
		loneAdjustment = columnBytes(&groups[0][0], true, loneIDs, true) - position[0]
	}

	namedBytes := sum(named)
	positionalBytes := sum(position[:firstSparse])
	legacyBytes := 0
	split, size = firstSparse, math.MaxInt
	for at := firstSparse; at <= len(fields); at++ {
		bytes := base + positionalBytes + namedBytes
		if at < len(fields) {
			bytes += 1 + len(namedMarker)
		}
		switch at {
		case 0:
			bytes += emptyRows
		case 1:
			bytes += loneAdjustment
		}
		if at == firstSparse {
			legacyBytes = bytes
		}
		mixed := at > firstSparse && at < len(fields)
		if bytes < size && (!mixed || legacyBytes-bytes >= minMixedSavings) {
			split, size = at, bytes
		}
		if at < len(fields) {
			positionalBytes += position[at]
			namedBytes -= named[at-firstSparse]
		}
	}
	return split, size
}

func tableHeader(headings []string, named bool) string {
	if named {
		headings = append(headings[:len(headings):len(headings)], namedMarker)
	}
	return strings.Join(headings, "\t")
}

// encodeTable writes rows as a table, or returns nil when they do not fit one.
func encodeTable(rows []*Object, opts tableOptions) *tableText {
	plan := planTable(rows, opts)
	if plan == nil {
		return nil
	}
	var b strings.Builder
	b.WriteString(tableHeader(plan.headings, plan.named))
	for _, row := range plan.rows {
		b.WriteByte('\n')
		b.WriteString(row)
	}
	bytes := b.Len()
	if plan.splitBytes >= 0 && bytes != plan.splitBytes {
		if !opts.compact {
			bytes = plan.splitBytes
		} else if len(plan.breakRows) > 0 && opts.stats != nil {
			opts.stats.used = true
		}
	}
	return &tableText{bytes: bytes, text: b.String()}
}

func planTable(rows []*Object, opts tableOptions) *tablePlan {
	var fields []string
	if opts.singleton && len(rows) == 1 {
		for _, m := range rows[0].ordered() {
			fields = append(fields, m.Key)
		}
	} else {
		fields = headerOrder(rows)
	}
	if len(fields) == 0 {
		return nil
	}
	keyed := len(opts.entryKeys) > 0
	sparse := opts.format >= legacy13

	fieldIndex := make(map[string]int, len(fields))
	for i, f := range fields {
		fieldIndex[f] = i
	}
	values := make([][]columnValue, len(fields))
	for r, row := range rows {
		for i := range row.members {
			m := &row.members[i]
			f := fieldIndex[m.Key]
			values[f] = append(values[f], columnValue{r, &m.Value})
		}
	}
	split := len(fields)
	if opts.format != legacy10 {
		for i := range values {
			if len(values[i]) < len(rows) {
				split = i
				break
			}
		}
	}
	firstSparse := split
	if !sparse && split == len(fields) && len(rows)*(len(fields)-1) >= opts.maxBytes {
		return nil
	}

	groupCount, minPresent := split, len(rows)
	if sparse {
		groupCount, minPresent = len(fields), 2
	}
	groups := make([][]column, groupCount)
	for i := range groups {
		groups[i] = flatten(column{path: []string{fields[i]}, values: values[i], nullable: -1}, minPresent, opts.compact)
	}

	ids := !keyed && len(groups) > 0 && len(groups[0][0].path) == 1 && fields[0] == "id"
	loneIDs := false
	if ids {
		for _, row := range rows {
			members := row.ordered()
			if len(members) == 0 || members[0].Key != "id" || members[0].Value.kind != KindString || !safeID(members[0].Value.s) {
				ids = false
				break
			}
		}
		loneIDs = ids
		for _, v := range groups[0][0].values {
			loneIDs = loneIDs && v.val.kind == KindString && !isEntryLookalike(v.val.s)
		}
	}

	splitBytes := -1
	if sparse && firstSparse < len(fields) {
		split, splitBytes = sparseSplit(rows, groups, values, fields, firstSparse, ids, loneIDs, &opts)
		if !opts.compact && splitBytes >= opts.maxBytes {
			return nil
		}
	}
	var columns []column
	for _, group := range groups[:split] {
		columns = append(columns, group...)
	}

	var breakRows map[int]bool
	if opts.format == legacy14 && !keyed && firstSparse == 0 {
		breakRows, columns = chooseBreakRows(rows, columns)
	}

	profile := profileV16
	if opts.stats != nil {
		profile = opts.stats.profile
	}
	choose := func(i int, lone func(string) bool) columnModifier {
		return chooseModifier(columns[i].values, modifierChoice{rows: len(rows), writeCell: opts.writeCell,
			rawID: i == 0 && ids, hoist: true, lone: lone, profile: profile})
	}
	mods := make([]columnModifier, len(columns))
	activeCount := 0
	for i := range columns {
		c := &columns[i]
		if opts.compact && len(breakRows) == 0 && c.nullable < 0 && !(len(c.path) == 1 && opts.skip[c.path[0]]) {
			mods[i] = choose(i, nil)
		}
		if !mods[i].hoisted() {
			activeCount++
		}
	}
	lone := !keyed && activeCount == 1
	var loneCheck func(string) bool
	if lone {
		loneCheck = isEntryLookalike
		for i := range mods {
			if mods[i].kind == modTemplate {
				mods[i] = choose(i, loneCheck)
			}
		}
	}

	firstPlain := len(mods) == 0 || mods[0].kind == modNone
	rawIDs := ids && firstPlain
	if lone {
		rawIDs = loneIDs && firstPlain
	}
	baseHeadings := make([]string, len(columns))
	headings := make([]string, 0, len(columns)+1)
	if keyed {
		headings = append(headings, "@key")
	}
	for i := range columns {
		typedID := i == 0 && !keyed && fields[0] == "id" && !rawIDs && firstPlain
		baseHeadings[i] = columns[i].heading(typedID)
		headings = append(headings, baseHeadings[i]+mods[i].heading())
	}
	if last := len(columns) - 1; last >= 0 && len(breakRows) == 0 && split == len(fields) &&
		headings[len(headings)-1] == namedMarker {
		// name=value here would read as the marker, not as a default.
		mods[last] = columnModifier{}
		headings[len(headings)-1] = baseHeadings[last]
	}

	labels := make([]string, len(columns))
	if len(breakRows) > 0 {
		for i := 1; i < len(columns); i++ {
			if needsLabel(&columns[i], breakRows) {
				labels[i] = baseHeadings[i] + "="
			}
		}
	}

	plan := &tablePlan{headings: headings, breakRows: breakRows, splitBytes: -1,
		named: len(breakRows) > 0 || split < len(fields)}
	if len(breakRows) > 0 {
		plan.splitBytes = splitBytes
	}
	next := 0
	if keyed {
		plan.active = append(plan.active, 0)
		next = 1
	}
	modCount, special := 0, false
	hasMod := false
	for i := range mods {
		if mods[i].hoisted() {
			plan.active = append(plan.active, -1)
		} else {
			plan.active = append(plan.active, next)
			next++
		}
		if mods[i].kind != modNone {
			modCount++
		}
		if opts.compact {
			hasMod = hasMod || mods[i].kind != modNone || columns[i].nullable >= 0
			special = special || columns[i].sparse
		}
	}
	if (hasMod || special) && opts.stats != nil {
		opts.stats.used = true
		opts.stats.saved += modCount * len(rows)
	}
	plan.trimTrailing = hasMod && !plan.named

	names := make(map[string]string, len(fields)-split)
	for _, f := range fields[split:] {
		names[f] = namedKey(f)
	}
	plan.rows = make([]string, len(rows))
	var cells []string
	for r, row := range rows {
		cells = cells[:0]
		if breakRows[r] {
			for _, m := range row.ordered() {
				cells = append(cells, namedKey(m.Key)+"="+opts.writeCell(&m.Value))
			}
			plan.rows[r] = strings.Join(cells, "\t")
			continue
		}
		if keyed {
			cells = append(cells, opts.entryKeys[r])
		}
		for i := range columns {
			if mods[i].hoisted() {
				continue
			}
			val := columns[i].at(r)
			switch {
			case val == nil:
				cells = append(cells, "")
			case mods[i].kind != modNone:
				cells = append(cells, mods[i].encodeCell(val, opts.writeCell, loneCheck))
			default:
				raw := positionalCell(val, i == 0 && rawIDs, lone, opts.writeCell)
				if labels[i] != "" {
					raw = labels[i] + raw
				} else if len(breakRows) > 0 && val.kind == KindString && strings.HasPrefix(raw, baseHeadings[i]+"=") {
					raw = quoteJSON(val.s)
				}
				cells = append(cells, raw)
			}
		}
		if len(names) > 0 {
			for _, m := range row.ordered() {
				if name, ok := names[m.Key]; ok {
					cells = append(cells, name+"="+opts.writeCell(&m.Value))
				}
			}
		}
		for plan.trimTrailing && len(cells) > 0 && cells[len(cells)-1] == "" {
			cells = cells[:len(cells)-1]
		}
		plan.rows[r] = strings.Join(cells, "\t")
	}
	return plan
}

// chooseBreakRows finds rows that fill under half of the header, which are
// shorter when they name every field. It drops columns only those rows use.
func chooseBreakRows(rows []*Object, columns []column) (map[int]bool, []column) {
	if len(columns) < 4 {
		return nil, columns
	}
	for i := range columns {
		if columns[i].nullable >= 0 {
			return nil, columns
		}
	}
	breakRows := map[int]bool{}
	widest := 0
	for r, row := range rows {
		size := row.Len()
		if size == 0 || size >= len(columns) || columns[0].at(r) != nil {
			continue
		}
		filled := 0
		for i := range columns {
			if columns[i].at(r) != nil {
				filled++
			}
		}
		if filled*2 < len(columns) {
			breakRows[r] = true
			widest = max(widest, size)
		}
	}
	if len(breakRows) == 0 {
		return nil, columns
	}
	var live []column
	for i := range columns {
		if columns[i].liveOutside(breakRows) {
			live = append(live, columns[i])
		}
	}
	if len(live) > widest {
		return breakRows, live
	}
	return breakRows, columns
}

// needsLabel reports whether a column repeats its name in each cell: when a
// break row has the field too, or when it holds only numbers.
func needsLabel(c *column, breakRows map[int]bool) bool {
	numeric := true
	for _, v := range c.values {
		if breakRows[v.row] {
			return true
		}
		numeric = numeric && v.val.kind == KindNumber
	}
	return numeric
}
