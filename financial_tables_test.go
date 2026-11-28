package htmldoc_test

import (
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
)

var requireReferenceCSV = flag.Bool("require-reference-csv", false, "compare all financial tables with the original reference CSVs")

func readFinancialFixture(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Table 4 of NVIDIA's Q2 FY2025 earnings release indents its labels at three
// different positions, each ending before the same four financial periods.
func TestNVIDIAIncomeStatementLabelAlignment(t *testing.T) {
	raw := readFinancialFixture(t, "testdata/nvidia-income-statement.html.gz")
	page, err := htmldoc.Parse(t.Context(), raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := page.Extract(t.Context(), htmldoc.Request{Tables: &htmldoc.TableOptions{}, Text: &htmldoc.TextOptions{}})
	if err != nil || len(result.Tables) != 1 {
		t.Fatalf("got %d tables, error %v", len(result.Tables), err)
	}
	table := result.Tables[0]
	want := [][]string{
		{"", "Three Months Ended", "Three Months Ended", "Six Months Ended", "Six Months Ended"},
		{"", "July 28,", "July 30,", "July 28,", "July 30,"},
		{"", "2024", "2023", "2024", "2023"},
		{"Revenue", "$30,040", "$13,507", "$56,084", "$20,699"},
		{"Cost of revenue", "7,466", "4,045", "13,105", "6,589"},
		{"Gross profit", "22,574", "9,462", "42,979", "14,110"},
		{"Operating expenses", "", "", "", ""},
		{"Research and development", "3,090", "2,040", "5,810", "3,916"},
		{"Sales, general and administrative", "842", "622", "1,618", "1,253"},
		{"Total operating expenses", "3,932", "2,662", "7,428", "5,169"},
	}
	if len(table.Rows) != 24 || table.ColCount != 5 {
		t.Fatalf("got %d rows and %d columns, want 24 rows with a label and four periods", len(table.Rows), table.ColCount)
	}
	for i, row := range want {
		if !slices.Equal(table.Rows[i], row) {
			t.Errorf("row %d: got %q, want %q", i+1, table.Rows[i], row)
		}
	}
	if table.CSV != result.Text+"\n" {
		t.Error("inline CSV differs from the extracted table")
	}
}

func TestJPMReportedAndManagedMeasures(t *testing.T) {
	raw := readFinancialFixture(t, "testdata/jpm-reported-managed.html.gz")
	page, err := htmldoc.Parse(t.Context(), raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := page.Extract(t.Context(), htmldoc.Request{Tables: &htmldoc.TableOptions{}, Text: &htmldoc.TextOptions{}})
	if err != nil || len(result.Tables) != 1 {
		t.Fatalf("got %d tables, error %v", len(result.Tables), err)
	}
	table := result.Tables[0]
	if table.ColCount != 10 || len(table.Rows) != 13 {
		t.Fatalf("got %d rows and %d columns, want 13 rows with one label and nine measures", len(table.Rows), table.ColCount)
	}
	for row, want := range map[int][]string{
		0:  {"", "2022", "2022", "2022", "2021", "2021", "2021", "2020", "2020", "2020"},
		1:  {"Year ended December 31, (in millions, except ratios)", "Reported", "Fully taxable-equivalent adjustments(a)", "Managedbasis", "Reported", "Fully taxable-equivalent adjustments(a)", "Managedbasis", "Reported", "Fully taxable-equivalent adjustments(a)", "Managedbasis"},
		2:  {"Other income", "$4,322", "$3,148", "$7,470", "$4,830", "$3,225", "$8,055", "$4,865", "$2,560", "$7,425"},
		3:  {"Total noninterest revenue", "61,985", "3,148", "65,133", "69,338", "3,225", "72,563", "65,388", "2,560", "67,948"},
		6:  {"Total noninterest expense", "76,140", "NA", "76,140", "71,343", "NA", "71,343", "66,656", "NA", "66,656"},
		12: {"Overhead ratio", "59%", "NM", "58%", "59%", "NM", "57%", "56%", "NM", "54%"},
	} {
		if !slices.Equal(table.Rows[row], want) {
			t.Errorf("row %d: got %q, want %q", row+1, table.Rows[row], want)
		}
	}
	if table.CSV != result.Text+"\n" {
		t.Error("inline CSV differs from the extracted table")
	}
}

// The reference CSVs are independent of htmldoc. Reviewed expectations
// record differences verified against the source HTML.
func TestFinancialTableFixtures(t *testing.T) {
	const dir = "testdata/financial"
	data, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Fixture       string
		KeepSingleRow bool
		Count         int
		Tables        []struct {
			Source, Published int
			CSV, FilingCSV    string
		}
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	// These one-based source tables must match their reference CSV even when
	// other tables in the same document use a reviewed expectation.
	required := map[string][]int{
		"self-closing-inline-xbrl":        {1, 2},
		"regional-sales-multiline-labels": {1},
		"registration-line-breaks":        {1},
		"single-row-numeric-values":       {1},
		"single-row-text-value":           {1},
		"amr-2023-q1-earnings":            {10, 14},
		"hims-2023-q3-earnings":           {4},
		"nrp-mineral-rights":              {1},
		"jpm-wholesale-credit-exposure":   {1},
		"pagerduty-comprehensive-loss":    {1},
		"sap-guidance-range":              {1},
		"sap-2023-results-and-outlook":    {3},
		"celsius-2020-q3-filing":          {7},
		"celsius-2020-q3-operations":      {1},
	}
	for _, tc := range cases {
		targets := required[tc.Fixture]
		delete(required, tc.Fixture)
		t.Run(tc.Fixture, func(t *testing.T) {
			raw := readFinancialFixture(t, filepath.Join(dir, tc.Fixture+".html.gz"))
			got, err := htmldoc.Tables(t.Context(), raw, htmldoc.WithKeepSingleRow(tc.KeepSingleRow))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.Count {
				t.Errorf("published %d tables, want %d", len(got), tc.Count)
			}
			if len(tc.Tables) != tc.Count {
				t.Fatalf("reference lists %d tables, want %d", len(tc.Tables), tc.Count)
			}
			for _, source := range targets {
				if !slices.ContainsFunc(got, func(tab htmldoc.Table) bool { return tab.SourceNumber == source }) {
					t.Errorf("missing required source table %d", source)
				}
			}
			for i, w := range tc.Tables {
				if w.Published != i+1 || w.Published > len(got) {
					t.Fatalf("missing published table %d", w.Published)
				}
				tab := got[w.Published-1]
				if tab.SourceNumber != w.Source || tab.PublishedNumber != w.Published {
					t.Fatalf("table identity (%d, %d), want (%d, %d)", tab.SourceNumber, tab.PublishedNumber, w.Source, w.Published)
				}
				expected := w.CSV
				if w.FilingCSV != "" {
					if slices.Contains(targets, w.Source) {
						t.Fatalf("cannot override required table %d", w.Source)
					}
					if !*requireReferenceCSV {
						expected = w.FilingCSV
					}
				}
				want, err := os.ReadFile(filepath.Join(dir, expected))
				if err != nil {
					t.Fatal(err)
				}
				if tab.CSV != string(want) {
					a, b := strings.Split(tab.CSV, "\n"), strings.Split(string(want), "\n")
					i := 0
					for i < len(a) && i < len(b) && a[i] == b[i] {
						i++
					}
					line := func(lines []string) string {
						if i == len(lines) {
							return "<EOF>"
						}
						return lines[i]
					}
					t.Errorf("source %d CSV differs at line %d\n got: %.250q\nwant: %.250q", w.Source, i+1, line(a), line(b))
					continue
				}
				rows, err := csv.NewReader(strings.NewReader(string(want))).ReadAll()
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(tab.Rows, rows) || tab.RowCount != len(rows) || tab.ColCount != len(rows[0]) || tab.CSVLength != len(want) {
					t.Errorf("source %d rows or metadata disagree with the reference CSV", w.Source)
				}
			}
		})
	}
	for fixture := range required {
		t.Errorf("missing required financial fixture %q", fixture)
	}
}
