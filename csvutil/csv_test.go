package csvutil

import (
	"errors"
	"reflect"
	"testing"
)

func TestFormatRoundTripsQuotesLineBreaksAndSingleEmptyRows(t *testing.T) {
	cases := []struct {
		name  string
		delim rune
		rows  [][]string
	}{
		{
			name:  "quotes and line breaks",
			delim: Comma,
			rows: [][]string{
				{"name", "quote"},
				{"Ann", `He said "yes"`},
				{"Bob", "two\nlines"},
				{"Cy", "a,b"},
			},
		},
		{
			name:  "single-column empty rows",
			delim: Comma,
			rows:  [][]string{{"one"}, {""}, {""}},
		},
		{
			name:  "tab delimited",
			delim: Tab,
			rows:  [][]string{{"Metric", "2024"}, {"Revenue, net", "1,000"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := Format(tc.rows, tc.delim, false)
			if err != nil {
				t.Fatalf("Format failed: %v", err)
			}
			got, err := ParseWithDelimiter(encoded, tc.delim)
			if err != nil {
				t.Fatalf("ParseWithDelimiter failed: %v", err)
			}
			if !reflect.DeepEqual(got, tc.rows) {
				t.Fatalf("round trip = %q, want %q (encoded=%q)", got, tc.rows, encoded)
			}
		})
	}
}

func TestInvalidDelimitersReturnSentinelError(t *testing.T) {
	for _, delim := range []rune{'"', '\n', '\r', '\uFFFD', -1} {
		if _, err := Format([][]string{{"a", "b"}}, delim, false); !errors.Is(err, ErrInvalidDelimiter) {
			t.Errorf("Format(%q) err = %v, want ErrInvalidDelimiter", delim, err)
		}
		if _, err := ParseWithDelimiter("a,b\n", delim); !errors.Is(err, ErrInvalidDelimiter) {
			t.Errorf("ParseWithDelimiter(%q) err = %v, want ErrInvalidDelimiter", delim, err)
		}
		if IsMostlyTextWithDelimiter("Note,Description\nOne,This is a full narrative sentence explaining policies.\n", delim, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
			t.Errorf("IsMostlyTextWithDelimiter(%q) = true, want false", delim)
		}
	}
}

func TestIsMostlyText(t *testing.T) {
	numeric := "Metric,2024,2023\nRevenue,$100,$90\nMargin,12.5%,11.0%\nOther,-,–\n"
	if IsMostlyText(numeric, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected numeric financial table with zero-dashes not to be classified as mostly text")
	}

	shortLabels := "Code,Name\nUS,United States\nGB,United Kingdom\n"
	if IsMostlyText(shortLabels, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected short one-liner table without sentences not to be classified as mostly text")
	}

	prose := "Note,Description\nOne,This is a full narrative sentence explaining accounting policies in detail.\nTwo,Another long narrative sentence describing contractual commitments and risks.\n"
	if !IsMostlyText(prose, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected prose table to be classified as mostly text")
	}

	tabProse := "Note\tDescription\nOne\tThis is a full narrative sentence explaining accounting policies in detail.\nTwo\tAnother long narrative sentence describing contractual commitments and risks.\n"
	if !IsMostlyTextWithDelimiter(tabProse, Tab, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected tab-delimited prose table to be classified as mostly text")
	}

	multilineProse := "Note,Description\nOne,\"This is a multi-line\nnarrative sentence explaining accounting policies in detail.\"\nTwo,\"Another multi-line\nnarrative sentence describing contractual commitments and risks.\"\n"
	if !IsMostlyText(multilineProse, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected multi-line quoted prose table to be classified as mostly text")
	}
}
