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
		{"market demand may decrease further", true},
		{"Mar 2024 Sep. (Sept) rose", false},
		{"May 2024 sales may decrease", false},
		{"NaN +Inf Infinity may decrease", true},
		{"(in millions, except per share data)", false},
		{"in millions actual demand may decrease", false},
		{"Revenue grew in millions of dollars during the quarter as enterprise demand accelerated sharply across North America.", true},
		{"2024-03-31 - – — − $100 (50%)", false},
		{"non-GAAP operating income improved year-over-year substantially", true},
	} {
		if got := IsMostlyTextRows([][]string{{tc.text}}, .7, .9); got != tc.prose {
			t.Errorf("%q got %t, want %t", tc.text, got, tc.prose)
		}
	}
}

func FuzzCSV(f *testing.F) {
	f.Add("a,\"b\"", "x\ny", ',')
	f.Add("α", "β", '\t')
	f.Add("", "", ',')
	f.Fuzz(func(t *testing.T, a, b string, delim rune) {
		if !utf8.ValidRune(delim) || delim == utf8.RuneError || strings.ContainsRune("\"\r\n", delim) {
			return
		}
		// Cleaned cells normalize source whitespace before CSV serialization.
		ca := strings.Join(strings.Fields(a), " ")
		cb := strings.Join(strings.Fields(b), " ")
		for _, rows := range [][][]string{
			{{ca, cb}, {"c", "d"}},
			{{ca}, {""}, {cb}},
		} {
			encoded, err := Format(rows, delim, false)
			if err != nil {
				t.Fatalf("Format(%q, %q) err: %v", rows, delim, err)
			}
			got, err := ParseWithDelimiter(encoded, delim)
			if err != nil || !reflect.DeepEqual(got, rows) {
				t.Fatalf("rows %q encoded %q got %q: %v", rows, encoded, got, err)
			}
		}
	})
}
