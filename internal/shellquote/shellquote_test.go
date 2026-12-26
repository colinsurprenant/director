package shellquote

import "testing"

func TestSingle(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/u/.director":   `'/Users/u/.director'`,
		"/Users/a b/.director": `'/Users/a b/.director'`,
		"/Users/o'brien/hub":   `'/Users/o'\''brien/hub'`,
		"it's a 'quoted' path": `'it'\''s a '\''quoted'\'' path'`,
		"$HOME/`x`":            `'$HOME/` + "`x`" + `'`,
		"":                     `''`,
	} {
		if got := Single(in); got != want {
			t.Errorf("Single(%q) = %s, want %s", in, got, want)
		}
	}
}
