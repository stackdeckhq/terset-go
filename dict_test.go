package terset

import "testing"

// The estimate picks between candidate texts, so each package must agree.
func TestEstimateTokens(t *testing.T) {
	for text, want := range map[string]int{
		"hello world":            2,
		"from  there\t3.14!?":    8,
		"a\u0085b\ufeffc\u0085d": 7,
		"🐬🐬! !\r\nx":             5,
		"𐐀𐐀𐐀𐐀":                   2,
		"𝟎𝟏𝟐𝟑Ⅻ௧":                 2,
		"α\u0345βa\u0301_δ":      5,
		"Ⅿ１௰ abc":                2,
		"連絡先：名前（オプション）":          6,
	} {
		if got := estimateTokens(text); got != want {
			t.Errorf("estimateTokens(%q) = %d, want %d", text, got, want)
		}
	}
}
