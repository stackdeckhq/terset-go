package terset

import "strings"

// ruleFeatures is the set of rule sentences a document needs.
type ruleFeatures uint32

const (
	featTable ruleFeatures = 1 << iota
	featEmpty
	featNamed
	featBreakRow
	featQuoted
	featJSON
	featID
	featKeyed
	featNested
	featPath
	featLabeledCell
	featChild
	featChildTag
	featConstCol
	featSeqCol
	featTemplateCol
	featDefaultCol
	featNullableNested
	featTemplateOne
	featTemplateMid
	featInline
	featISO
	featDict
)

func (f *ruleFeatures) add(flag ruleFeatures) {
	if f != nil {
		*f |= flag
	}
}

func (f ruleFeatures) has(flag ruleFeatures) bool { return f&flag != 0 }

func (f ruleFeatures) rules() string {
	var parts []string
	for _, rule := range fittedRules {
		if f.has(rule.flag) {
			parts = append(parts, rule.text)
		}
	}
	return strings.Join(parts, " ")
}

var fittedRules = []ruleSentence{
	{featTable, "Tables use tab-separated headers and rows."},
	{featEmpty, "Empty cells mean absent."},
	{featNamed, "After the header columns, a row lists its other fields as name=value. A field a row does not list is absent."},
	{featBreakRow, "A row with fewer cells than the header lists all its fields as name=value."},
	{featQuoted, "JSON quotes distinguish numeric, boolean or null text from scalars."},
	{featJSON, "Nested cells use JSON."},
	{featID, "A leading bare id header marks string IDs."},
	{featKeyed, "name{N} has N entries; the @key column holds each entry's key and is not a field."},
	{featNested, "Header a.b is field b in object a."},
	{featPath, "Key a/b is field b in object a."},
	{featLabeledCell, "A cell written as name=value under its own column belongs to that column."},
	{featChild, "For each field[] column, the shared header follows one space deeper, and child rows at that depth replace their parent\u2019s list cell."},
	{featChildTag, "With several child columns, a tab and space mark the child field before its rows."},
	{featConstCol, "col==v is constant for all rows (omitted)."},
	{featSeqCol, "col+=s[,d] generates a sequence by d (default +1, omitted)."},
	{featTemplateCol, "col~p*s (or col~p*m*s with left|right) wraps cells as text."},
	{featDefaultCol, "col=v sets blank default v."},
	{featNullableNested, "a?.b=null sets a to null."},
}

// RULES is the full set of rules for the baseline format. Use RulesFor for the
// rules that fit one document, and StaticRules for a fixed prompt.
const RULES = "Tables use tab-separated headers and rows. Empty cells mean absent. After the header columns, a row lists its other fields as name=value. A field a row does not list is absent. A row with fewer cells than the header lists all its fields as name=value. JSON quotes distinguish numeric, boolean or null text from scalars. Nested cells use JSON. A leading bare id header marks string IDs. name{N} has N entries; the @key column holds each entry's key and is not a field. Header a.b is field b in object a. Key a/b is field b in object a. A cell written as name=value under its own column belongs to that column."
