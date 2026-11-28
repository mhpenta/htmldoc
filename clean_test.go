package htmldoc

import (
	"reflect"
	"testing"
)

func TestCleanGridRemovesEmptyRowsIncludingZeroWidthSpace(t *testing.T) {
	grid := [][]string{
		{"", "\u200b", "   "},
		{"Metric", "FY24"},
		{"\u00a0", "\u200b"},
		{"Revenue", "100"},
	}
	got := financialGrid(t, grid)
	want := [][]string{
		{"Metric", "FY24"},
		{"Revenue", "100"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanGridCombinesCurrencyAndClosingParenColumns(t *testing.T) {
	// Typical SEC EDGAR table layout: currency symbol and closing paren in separate columns.
	grid := [][]string{
		{"Line Item", "Amount", "Amount", "Amount"},
		{"Revenue", "$", "1,234", ""},
		{"Net loss", "$", "(567", ")"},
		{"Margin", "", "12.5", ")%"},
	}
	got := financialGrid(t, grid)
	want := [][]string{
		{"Line Item", "Amount"},
		{"Revenue", "$1,234"},
		{"Net loss", "$(567)"},
		{"Margin", "12.5)%"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanGridCombinesStrictPercentColumn(t *testing.T) {
	grid := [][]string{
		{"Segment", "Share", "Share"},
		{"North", "60", "%"},
		{"South", "40", "%"},
	}
	got := financialGrid(t, grid)
	want := [][]string{
		{"Segment", "Share"},
		{"North", "60%"},
		{"South", "40%"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanGridMergesLeadingIndentedLabelColumnsOnlyBeforeNumbers(t *testing.T) {
	grid := [][]string{
		{"Assets", "", "Amount"},
		{"Current assets", "", ""},
		{"", "Cash", "500"},
		{"", "Inventory", "300"},
	}
	got := financialGrid(t, grid)
	want := [][]string{
		{"Assets", "Amount"},
		{"Current assets", ""},
		{"Cash", "500"},
		{"Inventory", "300"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanGridCollapsesMergeableAdjacentRows(t *testing.T) {
	grid := [][]string{
		{"Item", "FY24", "FY23"},
		{"Revenue", "100", ""},
		{"Revenue", "100", "90"},
		{"Cost", "40", "35"},
	}
	got := financialGrid(t, grid)
	want := [][]string{
		{"Item", "FY24", "FY23"},
		{"Revenue", "100", "90"},
		{"Cost", "40", "35"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanGridDedupesSplitAccountingParensInMerge(t *testing.T) {
	grid := [][]string{
		{"Item", "A", "A"},
		{"Loss", "(100", "(100)"},
		{"Gain", "$", "200"},
	}
	got := financialGrid(t, grid)
	want := [][]string{
		{"Item", "A"},
		{"Loss", "(100)"},
		{"Gain", "$200"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCleanGridHandlesDegenerateTablesWithoutPanicking(t *testing.T) {
	cases := [][][]string{
		nil,
		{},
		{{""}},
		{{"%", "%"}, {"%", "%"}},
		{{")", ")"}, {")", ")"}},
	}
	for _, tc := range cases {
		_ = financialGrid(t, tc)
	}
}

func TestCleanGridDoesNotMutateInput(t *testing.T) {
	input := [][]string{
		{"Line Item", "Amount", "Amount"},
		{"Revenue", "$", "1,234"},
		{"Cost", "$", "500"},
	}
	snapshot := [][]string{
		{"Line Item", "Amount", "Amount"},
		{"Revenue", "$", "1,234"},
		{"Cost", "$", "500"},
	}
	_ = financialGrid(t, input)
	if !reflect.DeepEqual(input, snapshot) {
		t.Fatalf("CleanGrid mutated input: got %q, want %q", input, snapshot)
	}
}

func TestCleanGridPreservesRepeatedObservations(t *testing.T) {
	grid := [][]string{{"Metric", "Actual", "Budget"}, {"Cash", "10", "10"}, {"Cash", "10", "10"}}
	if got := financialGrid(t, grid); !reflect.DeepEqual(got, grid) {
		t.Fatalf("got %q, want %q", got, grid)
	}
}

func financialGrid(t *testing.T, rows [][]string) [][]string {
	t.Helper()
	out, err := CleanRows(rows, CleanFinancial)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFinancialPassOrder(t *testing.T) {
	rows := [][]string{{"K", "Rate", "Rate", ""}, {"A", "12", "%", ""}}
	var stages []string
	_, err := clean(t.Context(), rows, 1, CleanFinancial, nil, func(stage string, view RowsView) {
		stages = append(stages, stage)
		if stage == "empty columns" && view.NumCols() != 3 || stage == "percent suffix" && view.Cell(1, 1) != "12%" {
			t.Fatal(stage, view)
		}
	})
	want := []string{"empty columns", "percent suffix", "currency prefix", "closing parenthesis", "leading labels", "adjacent rows", "final suffix"}
	if err != nil || !reflect.DeepEqual(stages, want) {
		t.Fatal(stages, err)
	}
}

func TestEqualAccountingObservations(t *testing.T) {
	for _, value := range []string{"(100)", "%", "$"} {
		input := [][]string{{"Metric", "FY", "FY"}, {"Cost", value, value}}
		if got := financialGrid(t, input); !reflect.DeepEqual(got, input) {
			t.Fatalf("independent observations merged: %q", got)
		}
	}
}
