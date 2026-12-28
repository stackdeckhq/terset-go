package terset

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// rowGroup is the run of child rows that belongs to one parent row.
type rowGroup struct {
	row, start, end int
}

type childCandidate struct {
	field  string
	rows   []*Object
	groups []rowGroup // ascending parent rows
}

type childColumnEnc struct {
	groups []rowGroup
	table  *childTableEnc
}

func (c *childColumnEnc) has(row int) bool {
	i := sort.Search(len(c.groups), func(i int) bool { return c.groups[i].row >= row })
	return i < len(c.groups) && c.groups[i].row == row
}

type groupRef struct {
	heading  string
	position int
	start    int
	end      int
	child    int
}

type childTableEnc struct {
	header       string
	rows         []string
	trimTrailing bool
	children     []*childColumnEnc
	groups       map[int][]groupRef
}

type childProfile struct {
	compact   bool
	profile   compactProfile
	writeCell func(*Value) string
}

// listOfRows returns the objects of a nonempty array of objects, or nil.
func listOfRows(v *Value) []*Object {
	if v == nil || v.kind != KindArray || len(v.a) == 0 {
		return nil
	}
	rows := make([]*Object, len(v.a))
	for i := range v.a {
		if v.a[i].kind != KindObject {
			return nil
		}
		rows[i] = v.a[i].o
	}
	return rows
}

func collectChildren(rows []*Object, depth int, p childProfile) map[string]*childColumnEnc {
	var candidates []*childCandidate
	byField := map[string]*childCandidate{}
	blocked := map[string]bool{}
	for index, row := range rows {
		for i := range row.members {
			field, value := row.members[i].Key, &row.members[i].Value
			if value.kind != KindNull && value.kind != KindArray {
				blocked[field] = true
			}
			if blocked[field] {
				continue
			}
			childRows := listOfRows(value)
			if childRows == nil {
				continue
			}
			c := byField[field]
			if c == nil {
				c = &childCandidate{field: field}
				byField[field] = c
				candidates = append(candidates, c)
			}
			start := len(c.rows)
			c.rows = append(c.rows, childRows...)
			c.groups = append(c.groups, rowGroup{index, start, len(c.rows)})
		}
	}
	children := map[string]*childColumnEnc{}
	for _, c := range candidates {
		if blocked[c.field] {
			continue
		}
		if table := planChildTable(c.rows, nil, depth+1, p); table != nil {
			children[c.field] = &childColumnEnc{groups: c.groups, table: table}
		}
	}
	return children
}

type childMatch struct {
	position int
	active   int
	field    string
	heading  string
}

func matchChildren(plan *tablePlan, keyed bool, children map[string]*childColumnEnc) []childMatch {
	var matches []childMatch
	for position, heading := range plan.headings {
		if keyed && position == 0 || plan.active[position] < 0 {
			continue
		}
		field := heading
		if strings.HasPrefix(heading, `"`) {
			if quotedEnd(heading, 0) != len(heading) {
				continue
			}
			key, err := readKey(heading)
			if err != nil {
				continue
			}
			field = key
		} else if strings.ContainsAny(heading, ".=~+") {
			continue
		}
		child := children[field]
		if child == nil {
			continue
		}
		broken := false
		for _, g := range child.groups {
			broken = broken || plan.breakRows[g.row]
		}
		if !broken {
			matches = append(matches, childMatch{position, plan.active[position], field, heading})
		}
	}
	return matches
}

func planChildTable(rows []*Object, keys []string, depth int, p childProfile) *childTableEnc {
	var children map[string]*childColumnEnc
	if depth < maxChildDepth {
		children = collectChildren(rows, depth, p)
	}
	for {
		if depth == 0 && len(children) == 0 {
			return nil
		}
		projected := rows
		var skip map[string]bool
		if len(children) > 0 {
			skip = make(map[string]bool, len(children))
			for field := range children {
				skip[field] = true
			}
			projected = make([]*Object, len(rows))
			for index, row := range rows {
				obj := &Object{}
				for _, m := range row.ordered() {
					if c := children[m.Key]; c != nil && c.has(index) {
						m.Value = Number(0)
					}
					obj.pushUnique(m.Key, m.Value)
				}
				projected[index] = obj
			}
		}
		var stats *compactStats
		if p.profile != profileV16 {
			stats = &compactStats{profile: p.profile}
		}
		plan := planTable(projected, tableOptions{
			format: legacy14, entryKeys: keys, maxBytes: math.MaxInt, writeCell: p.writeCell,
			singleton: depth > 0, compact: p.compact, skip: skip, stats: stats,
		})
		if plan == nil {
			return nil
		}
		var matches []childMatch
		if len(children) > 0 {
			matches = matchChildren(plan, len(keys) > 0, children)
		}
		if len(matches) == len(children) {
			table := &childTableEnc{rows: plan.rows, trimTrailing: plan.trimTrailing, groups: map[int][]groupRef{}}
			for i, m := range matches {
				plan.headings[m.position] = m.heading + childSuffix
				child := children[m.field]
				for _, g := range child.groups {
					table.groups[g.row] = append(table.groups[g.row], groupRef{m.heading, m.active, g.start, g.end, i})
				}
				table.children = append(table.children, child)
			}
			table.header = tableHeader(plan.headings, plan.named)
			return table
		}
		keep := make(map[string]*childColumnEnc, len(matches))
		for _, m := range matches {
			keep[m.field] = children[m.field]
		}
		children = keep
	}
}

func (t *childTableEnc) headers(indent string, out []string) []string {
	out = append(out, indent+t.header)
	for _, child := range t.children {
		out = child.table.headers(indent+" ", out)
	}
	return out
}

func (t *childTableEnc) body(start, end int, indent string, out []string) []string {
	for row := start; row < end; row++ {
		groups := t.groups[row]
		if len(groups) == 0 {
			out = append(out, indent+t.rows[row])
			continue
		}
		var kept []string
		for pos, cell := range strings.Split(t.rows[row], "\t") {
			omitted := false
			for _, g := range groups {
				omitted = omitted || g.position == pos
			}
			if !omitted {
				kept = append(kept, cell)
			}
		}
		for t.trimTrailing && len(kept) > 0 && kept[len(kept)-1] == "" {
			kept = kept[:len(kept)-1]
		}
		out = append(out, indent+strings.Join(kept, "\t"))
		for _, g := range groups {
			if len(t.children) > 1 {
				out = append(out, indent+" "+childTag+g.heading)
			}
			out = t.children[g.child].table.body(g.start, g.end, indent+" ", out)
		}
	}
	return out
}

func (t *childTableEnc) render() string {
	return strings.Join(t.body(0, len(t.rows), "", t.headers("", nil)), "\n")
}

// childTableCandidate rewrites the tables of baseline as parent and child
// tables where the rows hold lists of objects.
func childTableCandidate(value *Value, baseline string, p childProfile) string {
	if value.kind == KindArray {
		if len(value.a) < 2 {
			return baseline
		}
		if rows := listOfRows(value); rows != nil {
			if table := planChildTable(rows, nil, 0, p); table != nil {
				return "[" + strconv.Itoa(len(rows)) + "]\n" + table.render()
			}
		}
		return baseline
	}
	if baseline == "{}" {
		return baseline
	}

	lines := strings.Split(baseline, "\n")
	var parts []string
	for index := 0; index < len(lines); {
		m, err := matchEntry(lines[index], true)
		if m == nil || err != nil {
			return baseline
		}
		count := m.listCount
		if count == "" {
			count = m.keyedCount
		}
		next := index + 1
		if count != "" {
			n, err := strconv.Atoi(count)
			if err != nil {
				return baseline
			}
			next = index + n + 2
		}

		entry := value
		for _, raw := range m.keys {
			key, err := readKey(raw)
			if err != nil || entry == nil || entry.kind != KindObject {
				entry = nil
				break
			}
			entry = entry.o.lookup(key)
		}
		var keys []string
		var rows []*Object
		if m.keyedCount != "" {
			keys, rows = keyedRows(entry)
		} else if rows = listOfRows(entry); len(rows) < 2 {
			rows = nil
		}
		var table *childTableEnc
		if rows != nil {
			table = planChildTable(rows, keys, 0, p)
		}
		if table != nil {
			size := "[" + strconv.Itoa(len(rows)) + "]"
			if len(keys) > 0 {
				size = "{" + strconv.Itoa(len(keys)) + "}"
			}
			parts = append(parts, strings.Join(m.keys, "/")+size+":\n"+table.render())
		} else {
			parts = append(parts, strings.Join(lines[index:min(next, len(lines))], "\n"))
		}
		index = next
	}
	return strings.Join(parts, "\n")
}

// keyedRows returns the keys and rows of an object that holds two or more
// objects, or nil.
func keyedRows(v *Value) ([]string, []*Object) {
	if v == nil || v.kind != KindObject || v.o.Len() < 2 {
		return nil, nil
	}
	members := v.o.ordered()
	keys := make([]string, len(members))
	rows := make([]*Object, len(members))
	for i, m := range members {
		if m.Value.kind != KindObject {
			return nil, nil
		}
		keys[i], rows[i] = m.Key, m.Value.o
	}
	return keys, rows
}

func isChildHeading(heading string) bool {
	name, ok := strings.CutSuffix(heading, childSuffix)
	if !ok {
		return false
	}
	if strings.HasPrefix(name, `"`) {
		return quotedEnd(name, 0) == len(name)
	}
	return !strings.ContainsAny(name, "=+~") && !strings.Contains(name, "?.")
}

func hasChildHeading(header string) bool {
	if !strings.Contains(header, childSuffix) {
		return false
	}
	for _, heading := range strings.Split(header, "\t") {
		if isChildHeading(heading) {
			return true
		}
	}
	return false
}

type tableReader func(lines []string, start, count int, keyed bool, rowDepth int) (Value, error)

type childColumnDec struct {
	name     string
	position int
	field    string
	table    *childTableDec
	groups   []rowGroup // ascending parent rows
}

type childTableDec struct {
	lines    []string
	keyed    bool
	rowDepth int
	width    int
	trimmed  bool
	children []*childColumnDec
}

type childReader struct {
	lines  []string
	cursor int
	tagged bool
}

// indent returns the leading spaces of the next line, or -1 at the end.
func (r *childReader) indent() int {
	if r.cursor >= len(r.lines) {
		return -1
	}
	line := r.lines[r.cursor]
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func (r *childReader) take(depth int) (string, error) {
	if r.indent() != depth {
		return "", syntaxError("Wrong child indentation or row count.")
	}
	r.cursor++
	return r.lines[r.cursor-1][depth:], nil
}

func (r *childReader) header(depth int, keyed bool, rowDepth int) (*childTableDec, error) {
	if depth > maxChildDepth {
		return nil, syntaxError("Too many child levels.")
	}
	line, err := r.take(depth)
	if err != nil {
		return nil, err
	}
	headings := strings.Split(line, "\t")
	named := headings[len(headings)-1] == namedMarker
	positional := len(headings)
	if named {
		positional--
	}
	table := &childTableDec{keyed: keyed, rowDepth: rowDepth}
	names := map[string]bool{}
	hasMod := false
	for i, heading := range headings[:positional] {
		if keyed && i == 0 {
			table.width++
			continue
		}
		if isChildHeading(heading) {
			name := heading[:len(heading)-len(childSuffix)]
			if !strings.HasPrefix(name, `"`) && !isSimpleSegment(name) {
				return nil, syntaxError("Invalid child heading.")
			}
			if names[name] {
				return nil, syntaxError("Duplicate or conflicting header.")
			}
			names[name] = true
			headings[i] = name
			field, err := readKey(name)
			if err != nil {
				return nil, err
			}
			child, err := r.header(depth+1, false, rowDepth+2)
			if err != nil {
				return nil, err
			}
			table.children = append(table.children,
				&childColumnDec{name: name, position: table.width, field: field, table: child})
			table.width++
			continue
		}
		hasMod = hasMod || hasHeaderModifier(heading)
		if !isHoistedHeading(heading) {
			table.width++
		}
	}
	table.lines = []string{strings.Join(headings, "\t")}
	table.trimmed = hasMod && !named
	return table, nil
}

func (r *childReader) childOf(table *childTableDec, depth, prior int) (*childColumnDec, error) {
	switch len(table.children) {
	case 0:
		return nil, syntaxError("Unexpected child rows.")
	case 1:
		return table.children[0], nil
	}
	tag, err := r.take(depth + 1)
	if err != nil {
		return nil, err
	}
	if name, ok := strings.CutPrefix(tag, childTag); ok {
		for _, c := range table.children {
			if c.name == name && c.position > prior {
				r.tagged = true
				return c, nil
			}
		}
	}
	return nil, syntaxError("Invalid child group tag or order.")
}

func (r *childReader) row(table *childTableDec, depth int) error {
	raw, err := r.take(depth)
	if err != nil {
		return err
	}
	var omitted []int // ascending positions
	prior := -1
	rowIndex := len(table.lines) - 1
	for r.indent() == depth+1 {
		child, err := r.childOf(table, depth, prior)
		if err != nil {
			return err
		}
		start := len(child.table.lines) - 1
		for r.indent() == depth+1 && !strings.HasPrefix(r.lines[r.cursor][depth+1:], childTag) {
			if err := r.row(child.table, depth+1); err != nil {
				return err
			}
		}
		end := len(child.table.lines) - 1
		if start == end {
			return syntaxError("Empty child group.")
		}
		if n := len(child.groups); n > 0 && child.groups[n-1].row == rowIndex {
			child.groups[n-1] = rowGroup{rowIndex, start, end}
		} else {
			child.groups = append(child.groups, rowGroup{rowIndex, start, end})
			omitted = append(omitted, child.position)
		}
		prior = child.position
	}
	if r.indent() > depth+1 {
		return syntaxError("Wrong child indentation or row count.")
	}
	if len(omitted) == 0 {
		table.lines = append(table.lines, raw)
		return nil
	}

	var cells []string
	if raw != "" || len(omitted) != table.width && !table.trimmed {
		cells = strings.Split(raw, "\t")
	}
	total := len(cells) + len(omitted)
	if table.trimmed {
		total = max(total, table.width)
	}
	restored := make([]string, 0, total)
	next := 0
	for pos := 0; pos < total; pos++ {
		switch {
		case len(omitted) > 0 && omitted[0] == pos:
			restored = append(restored, "0")
			omitted = omitted[1:]
		case next < len(cells):
			restored = append(restored, cells[next])
			next++
		default:
			restored = append(restored, "")
		}
	}
	if next != len(cells) {
		return syntaxError("Wrong cell count.")
	}
	for table.trimmed && len(restored) > 0 && restored[len(restored)-1] == "" {
		restored = restored[:len(restored)-1]
	}
	table.lines = append(table.lines, strings.Join(restored, "\t"))
	return nil
}

// rowObjects lists the row objects of a decoded table in row order.
func rowObjects(v *Value) []*Object {
	var rows []*Object
	add := func(row *Value) {
		if row.kind == KindObject {
			rows = append(rows, row.o)
		} else {
			rows = append(rows, nil)
		}
	}
	switch v.kind {
	case KindArray:
		for i := range v.a {
			add(&v.a[i])
		}
	case KindObject:
		for _, m := range v.o.ordered() {
			add(&m.Value)
		}
	}
	return rows
}

func (t *childTableDec) materialize(read tableReader) (Value, error) {
	value, err := read(t.lines, 0, len(t.lines)-1, t.keyed, t.rowDepth)
	if err != nil {
		return Value{}, err
	}
	if len(t.children) == 0 {
		return value, nil
	}
	rows := rowObjects(&value)
	for _, child := range t.children {
		if len(child.groups) == 0 {
			return Value{}, syntaxError("Missing child rows.")
		}
		list, err := child.table.materialize(read)
		if err != nil {
			return Value{}, err
		}
		if list.kind != KindArray {
			return Value{}, syntaxError("Expected child rows.")
		}
		for _, g := range child.groups {
			if g.row >= len(rows) || rows[g.row] == nil {
				return Value{}, syntaxError("Missing child cell.")
			}
			slot := rows[g.row].lookup(child.field)
			if slot == nil || slot.kind != KindNumber || slot.n != 0 {
				return Value{}, syntaxError("Missing child cell.")
			}
			// The capacity ends here, so an append cannot reach the next parent.
			*slot = Array(list.a[g.start:g.end:g.end]...)
		}
	}
	return value, nil
}

// readChildTable reads a table whose header has child columns. It returns the
// value and the line after the table.
func readChildTable(lines []string, start, count int, keyed bool, rowDepth int, read tableReader) (v Value, next int, tagged bool, err error) {
	if count > len(lines)-start-1 {
		return v, 0, false, syntaxError("Row count mismatch.")
	}
	r := &childReader{lines: lines, cursor: start}
	table, err := r.header(0, keyed, rowDepth)
	if err != nil {
		return v, 0, false, err
	}
	for i := 0; i < count; i++ {
		if err := r.row(table, 0); err != nil {
			return v, 0, false, err
		}
	}
	if r.indent() > 0 {
		return v, 0, false, syntaxError("Wrong child indentation or row count.")
	}
	v, err = table.materialize(read)
	return v, r.cursor, r.tagged, err
}
