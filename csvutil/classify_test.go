package csvutil

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTokenClassification(t *testing.T) {
	for _, tc := range []struct {
		text  string
		prose bool
	}{
		{"market demand may decrease further", true}, {"Mar 2024 Sep. (Sept) rose", false},
		{"May 2024 sales may decrease", false}, {"NaN +Inf Infinity may decrease", true},
		{"in millions actual demand may decrease", false},
	} {
		if got := IsMostlyTextRows([][]string{{tc.text}}, .7, .9); got != tc.prose {
			t.Errorf("%q got %t", tc.text, got)
		}
	}
}
func FuzzCSV(f *testing.F) {
	f.Add("a,\"b\"", "x\ny", ',')
	f.Add("α", "β", '\t')
	f.Fuzz(func(t *testing.T, a, b string, delim rune) {
		if !utf8.ValidRune(delim) || delim == utf8.RuneError || strings.ContainsRune("\"\r\n", delim) {
			return
		}
		// Cleaned cells normalize source whitespace before CSV serialization.
		rows := [][]string{{strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " ")}, {"c", "d"}}
		got, err := ParseWithDelimiter(Format(rows, delim, false), delim)
		if err != nil || !reflect.DeepEqual(got, rows) {
			t.Fatalf("rows %q got %q: %v", rows, got, err)
		}
	})
}
