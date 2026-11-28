package htmldoc

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExactPaddingAndSpanCharges(t *testing.T) {
	// First row has two cells, second row has a carried cell plus two authored
	// cells. The widened table pads the first row and reserves one future span.
	raw := "<table><tr><td rowspan=2>A</td><td>B</td></tr><tr><td>C</td><td>D</td></tr></table>"
	const cost = 5*17 + 16 + 16
	r := both()
	p := page(t, raw, Limits{MaxExpandedBytes: cost})
	out := runExtract(t, p, r)
	if out.Tables[0].CSV != "A,B,\nA,C,D\n" {
		t.Fatal(out.Tables)
	}
	_, err := page(t, raw, Limits{MaxExpandedBytes: cost - 1}).Extract(t.Context(), r)
	var limit *TableLimitError
	if !errors.As(err, &limit) || limit.Reason != "expanded bytes" || limit.TableID.NodeID == 0 {
		t.Fatal(err)
	}
	raw = "<table><tr><td colspan=999999999999999999999>A</td><td colspan=1000>B</td><td>C</td></tr></table>"
	_, err = page(t, raw, Limits{}).Extract(t.Context(), r)
	if !errors.As(err, &limit) || limit.Reason != "width" || limit.Limit != 2000 {
		t.Fatal(err)
	}
}
func TestSerializedPayloadAccounting(t *testing.T) {
	r := both()
	r.Scope = ScopeSelector("table")
	r.SourceMap = true
	r.TableRules.Delimiter = '🍵'
	r.Tables.PreviewRows = 1
	r.Tables.IncludeHTML = true
	r.Tables.IncludeLabel = true
	raw := strings.Replace(simple, "<table>", "<table aria-label='Test'>", 1)
	out := runExtract(t, page(t, raw, Limits{}), r)
	table := out.Tables[0]
	n := len(out.SourceMap.Text) + len(out.Text) + len(table.HTML) + len(table.CSVPreview) + len(table.Label) + len(table.CSV)
	for _, row := range table.Rows {
		for _, s := range row {
			n += len(s)
		}
	}
	if out := runExtract(t, page(t, raw, Limits{MaxOutputBytes: int64(n)}), r); out.Tables[0].CSVPreview != "K🍵V" {
		t.Fatal(out)
	}
	got, err := page(t, raw, Limits{MaxOutputBytes: int64(n - 1)}).Extract(t.Context(), r)
	var size *OutputLimitError
	if !errors.As(err, &size) || size.Limit != int64(n-1) || !reflect.DeepEqual(got, Result{}) {
		t.Fatal(got, err)
	}
}
func TestLowCostPreviewAndInvalidOptions(t *testing.T) {
	raw := strings.Replace(simple, ">A</td>", ">"+strings.Repeat("long", 1000)+"</td>", 1)
	r := Request{Tables: &TableOptions{PreviewOnly: true, PreviewRows: 1}}
	v := runExtract(t, page(t, raw, Limits{MaxOutputBytes: 3}), r).Tables[0]
	if v.CSVPreview != "K,V" || v.Rows != nil || v.CSV != "" || v.RowCount != 2 {
		t.Fatal(v)
	}
	for _, r := range []Request{
		{},
		{SourceMap: true, TableRules: TableRules{Delimiter: '\n'}},
		{Tables: &TableOptions{PreviewRows: -1}},
		{Records: &RecordOptions{MaxGroups: -1}},
		{Text: &TextOptions{}, TableRules: TableRules{Clean: 5}},
		{Tables: &TableOptions{}, TableRules: TableRules{NoLinks: true, MaxLinks: 2}},
	} {
		_, err := page(t, raw, Limits{}).Extract(t.Context(), r)
		if !errors.Is(err, ErrInvalidOptions) {
			t.Fatal(err)
		}
	}
}
func TestFinancialAndMinimalRaggedGrids(t *testing.T) {
	grid := [][]string{{" Item ", "FY", "FY"}, {" Revenue", "$", "100"}, {"Net"}, {"\u200b"}}
	want := [][]string{{"Item", "FY"}, {"Revenue", "$100"}, {"Net", ""}}
	got, err := CleanRows(grid, CleanFinancial)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	got, err = CleanRows(grid, CleanMinimal)
	if err != nil || len(got) != 3 || got[2][2] != "" || grid[0][0] != " Item " {
		t.Fatal(got, err, grid)
	}
}
func TestLabelWindowAndBoundaries(t *testing.T) {
	p := page(t, "<p>Older</p><div><h2>Section</h2></div><nav>Ignore</nav><p>Recent</p>"+simple+"<div>"+simple+"</div>"+simple, Limits{})
	r := Request{Tables: &TableOptions{IncludeLabel: true}}
	result := runExtract(t, p, r)
	if result.Tables[0].Label != "Section Recent" || result.Tables[1].Label != "" || result.Tables[2].Label != "" {
		t.Fatal(result.Tables)
	}
	p = page(t, "<p>"+strings.Repeat("é🍵 ", 200)+"Last</p>"+simple, Limits{})
	label := runExtract(t, p, r).Tables[0].Label
	if !utf8.ValidString(label) || !strings.HasPrefix(label, "...") || len(label) > 803 || !strings.HasSuffix(label, "Last") {
		t.Fatal(label)
	}
}
func TestProseFormattingAndGridBoundaries(t *testing.T) {
	req := both()
	req.Text.ImagesAsMarkdown = true
	req.TableRules.Delimiter = '\t'
	req.TableRules.DivGrids = true
	row := func(a, b string) string { return "<div><div><div>" + a + "</div><div>" + b + "</div></div></div>" }
	raw := "<p>•</p><p>First&nbsp;  <b>point</b></p><img src='/x' alt='A' title='T'><section>" + row("FY", "Value") + row("2025", "12") + "note" + row("2026", "14") + "</section>" +
		"<table><tr><th>Quarter</th><th>Actual</th><th>Budget</th></tr><tr><td></td><td>90</td><td></td></tr></table>"
	out := runExtract(t, page(t, raw, Limits{}), req)
	want := "• First point\n![A](/x \"T\")\nFY\tValue\n2025\t12\nnote\n2026\t14\nQuarter\tActual\tBudget\n\t90\t"
	if out.Text != want || len(out.Tables) != 2 {
		t.Fatal(out.Text, out.Tables)
	}
}
func TestCanceledHookDiscardsAllOutputAndReleasesSlot(t *testing.T) {
	e := New(&ExtractorOptions{MaxConcurrency: 1})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := both()
	req.SourceMap = true
	req.Tables.IncludeLabel = true
	req.Tables.LabelFunc = func(ctx context.Context, _ Element, _ RowsView) string {
		cancel()
		if ctx.Err() == nil {
			t.Fatal("missing hook context")
		}
		return "late"
	}
	r, err := e.Extract(ctx, []byte(simple), nil, req)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(r, Result{}) {
		t.Fatal(r, err)
	}
	if _, err = e.Extract(t.Context(), []byte(simple), nil, both()); err != nil {
		t.Fatal(err)
	}
}
