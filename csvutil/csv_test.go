package csvutil

import (
	"reflect"
	"testing"
)

func TestFormatRoundTripsQuotesAndLineBreaks(t *testing.T) {
	table := [][]string{
		{"name", "quote"},
		{"Ann", `He said "yes"`},
		{"Bob", "two\nlines"},
		{"Cy", "a,b"},
	}
	got, err := Parse(Format(table, Comma, false))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !reflect.DeepEqual(got, table) {
		t.Fatalf("round trip = %q, want %q", got, table)
	}
}

func TestChangeDelimiter(t *testing.T) {
	input := "a,b,c\n\"1,000\",2,3\n"
	got, err := ChangeDelimiter(input, Tab, true)
	if err != nil {
		t.Fatalf("ChangeDelimiter failed: %v", err)
	}
	want := "a\tb\tc\n1,000\t2\t3\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestChangeDelimiterToleratesRaggedRowsWhenIgnoringErrors(t *testing.T) {
	input := "a,b\n1,2,3\n"
	if _, err := ChangeDelimiter(input, Tab, false); err == nil {
		t.Fatal("expected error for ragged row when ignoreErrors=false")
	}
	got, err := ChangeDelimiter(input, Tab, true)
	if err != nil {
		t.Fatalf("ChangeDelimiter with ignoreErrors=true failed: %v", err)
	}
	want := "a\tb\n1\t2\t3\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAnalyzeColumns(t *testing.T) {
	input := "a,b,c\n1,2\n4,5,6,7\n8,9,10\n"
	maxCols, headerCols, invalid := AnalyzeColumns(input, Comma)
	if maxCols != 4 || headerCols != 3 || !reflect.DeepEqual(invalid, []int{1, 2}) {
		t.Fatalf("got max=%d header=%d invalid=%v", maxCols, headerCols, invalid)
	}
}

func TestIsMostlyText(t *testing.T) {
	numeric := "Metric,2024,2023\nRevenue,$100,$90\nMargin,12.5%,11.0%\n"
	if IsMostlyText(numeric, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected numeric financial table not to be classified as mostly text")
	}

	shortLabels := "Code,Name\nUS,United States\nGB,United Kingdom\n"
	if IsMostlyText(shortLabels, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected short one-liner table without sentences not to be classified as mostly text")
	}

	prose := "Note,Description\nOne,This is a full narrative sentence explaining accounting policies in detail.\nTwo,Another long narrative sentence describing contractual commitments and risks.\n"
	if !IsMostlyText(prose, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected prose table to be classified as mostly text")
	}

	multilineProse := "Note,Description\nOne,\"This is a multi-line\nnarrative sentence explaining accounting policies in detail.\"\nTwo,\"Another multi-line\nnarrative sentence describing contractual commitments and risks.\"\n"
	if !IsMostlyText(multilineProse, DefaultSentenceRatioThreshold, DefaultTextRatioThreshold) {
		t.Fatal("expected multi-line quoted prose table to be classified as mostly text")
	}
}

func TestPreviewPreservesQuotedMultilineCells(t *testing.T) {
	input := "Name,Notes\nAlice,\"Line 1\nLine 2\"\nBob,Line 3\n"
	got := Preview(input, 2)
	want := "Name,Notes\nAlice,\"Line 1\nLine 2\""
	if got != want {
		t.Fatalf("Preview = %q, want %q", got, want)
	}
}

func TestAnalyzeColumnsInvalidDelimiter(t *testing.T) {
	for _, delim := range []rune{'"', '\n', '\r', '\uFFFD', -1} {
		maxCols, headerCols, invalid := AnalyzeColumns("a,b\n1,2\n", delim)
		if maxCols != 0 || headerCols != 0 || len(invalid) != 0 {
			t.Errorf("delimiter %q: got %d, %d, %v", delim, maxCols, headerCols, invalid)
		}
	}
}

func TestPreviewFinalEmptyRecords(t *testing.T) {
	if got := PreviewWithDelimiter("one\n\"\"\n\"\"\n", ',', 3); got != "one\n\n" {
		t.Fatalf("%q", got)
	}
}
