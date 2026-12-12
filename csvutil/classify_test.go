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
		{"1.5e-3 0x1p2 +42.5 -1,234.56 rose", false},
		{"1e999 " + strings.Repeat("9", 310) + " 1.2.3 alpha beta", true},
		{"IN MILLIONS actual demand may decrease", false},
		{"in  millions actual demand may decrease", true},
		{"May 0 May 32 demand may decrease", true},
		{"JANUARY (Sept.) MAY 15 demand rose", false},
	} {
		if got := IsMostlyTextRows([][]string{{tc.text}}, .7, .9); got != tc.prose {
			t.Errorf("%q got %t, want %t", tc.text, got, tc.prose)
		}
	}
}

func BenchmarkIsMostlyText(b *testing.B) {
	rows := [][]string{
		{"Line Item (in millions)", "Q3 2025", "Q3 2024", "Change"},
		{"Revenue from operations", "$1,240.5", "$1,048.2", "18.3%"},
		{"Cost of revenue", "443.9", "398.1", "11.5%"},
		{"Gross profit", "796.6", "650.1", "22.5%"},
		{"Research and development", "210.4", "185.0", "13.7%"},
		{"Sales, general and administrative", "195.2", "178.9", "9.1%"},
		{"Operating income", "$391.0", "$286.2", "36.6%"},
	}
	encoded, err := Format(rows, Comma, false)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("CSV", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if IsMostlyText(encoded, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
				b.Fatal("classified financial table as text")
			}
		}
	})
	b.Run("Rows", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if IsMostlyTextRows(rows, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
				b.Fatal("classified financial table as text")
			}
		}
	})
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
