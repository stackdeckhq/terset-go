package terset

import "strings"

type ruleSentence struct {
	flag ruleFeatures
	text string
}

const blankWithDefault = "Blank cells mean absent, except under col=v, where they mean v."

var addedRules = []ruleSentence{
	{featTemplateMid, "col~p*m*s splits a cell at | and writes p+left+m+right+s."},
	{featISO, "col@mask fills each # in mask with the cell's next digit."},
	{featInline, "Unquoted words in {} and [] are strings; true, false, null and numbers keep their types."},
	{featDict, "@dict lists text; ^0 to ^z insert entry 0 to 35 and ^^ is ^."},
}

// rules17 writes the fitted rules of text that needs Format 1.7.
func rules17(f ruleFeatures) string {
	mixedBlank := f.has(featEmpty) && f.has(featDefaultCol)
	var out []string
	for _, table := range [][]ruleSentence{fittedRules, addedRules} {
		for _, rule := range table {
			if !f.has(rule.flag) {
				continue
			}
			text := rule.text
			switch rule.flag {
			case featJSON:
				if f.has(featInline) {
					continue
				}
			case featEmpty:
				if mixedBlank {
					text = blankWithDefault
				}
			case featDefaultCol:
				if mixedBlank {
					continue
				}
				text = "col=v gives blank cells the value v."
			case featNested:
				text = "Header a.b is nested field b inside object a, not a field named a.b."
			case featTemplateCol:
				if !f.has(featTemplateOne) {
					continue
				}
				text = "col~p*s writes each cell as p+cell+s."
			}
			out = append(out, text)
		}
	}
	return strings.Join(out, " ")
}

// staticCompactRules covers every compact output of Format 1.6, or 1.7 when
// latest is set.
func staticCompactRules(latest bool) string {
	tables := [][]ruleSentence{fittedRules}
	if latest {
		tables = append(tables, addedRules)
	}
	var out []string
	for _, table := range tables {
		for _, rule := range table {
			text := rule.text
			switch {
			case rule.flag == featDefaultCol, rule.flag == featJSON && latest:
				continue
			case rule.flag == featEmpty:
				text = "Blank cells mean absent, except under col=v, where they mean v (or p+v+s under col~p*s=v)."
			case rule.flag == featBreakRow:
				text = "A break row whose cells are all name=value lists all its fields by name."
			case rule.flag == featDict:
				text = "In a document starting with @dict, @dict lists text; ^0 to ^z insert entry 0 to 35 and ^^ is ^."
			case latest:
				text = rules17(rule.flag | featTemplateOne)
			}
			out = append(out, text)
		}
	}
	return strings.Join(out, " ")
}
