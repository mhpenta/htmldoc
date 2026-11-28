package htmldoc_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
)

func TestPlainTextPublicAPI(t *testing.T) {
	raw := []byte(`<nav>Index</nav><main><p>Fleet<img src="/fleet.png" alt=" chart "></p><table><tr><td>Port</td><td>Ships</td></tr><tr><td>Lima</td><td>2</td></tr></table></main>`)
	page, err := htmldoc.Parse(t.Context(), raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	ext := htmldoc.New(nil)
	for _, tc := range []struct {
		name string
		opts []htmldoc.Option
		want string
	}{
		{"default", nil, "Index\nFleet\nPort,Ships\nLima,2"},
		{"main with images", []htmldoc.Option{htmldoc.WithMainContent(), htmldoc.WithImagesAsMarkdown(true)}, "Fleet\n![chart](/fleet.png)\nPort,Ships\nLima,2"},
		{"tables as text", []htmldoc.Option{htmldoc.WithoutCSVTables()}, "Index\nFleet\nPort\nShips\nLima\n2"},
		{"table as TSV", []htmldoc.Option{htmldoc.WithSelector("table"), htmldoc.WithCSVDelimiter('\t')}, "Port\tShips\nLima\t2"},
		{"last option wins", []htmldoc.Option{htmldoc.WithMainContent(), htmldoc.WithSelector("nav")}, "Index"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := htmldoc.PlainText(t.Context(), raw, tc.opts...)
			if err != nil || got != tc.want {
				t.Fatalf("PlainText = %q, %v; want %q", got, err, tc.want)
			}
			got, err = page.PlainText(t.Context(), tc.opts...)
			if err != nil || got != tc.want {
				t.Fatalf("page.PlainText = %q, %v; want %q", got, err, tc.want)
			}
			got, err = ext.PlainText(t.Context(), raw, tc.opts...)
			if err != nil || got != tc.want {
				t.Fatalf("ext.PlainText = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestTablesRecordsAndSourceMapEntryPoints(t *testing.T) {
	raw := []byte(`<main><h2>Summary</h2><table><tr><th>Metric</th><th>FY24</th><th>FY24</th></tr><tr><td>Revenue</td><td>$</td><td>100</td></tr></table><ul><li class="card"><b>First item</b></li><li class="card"><b>Second item</b></li><li class="card"><b>Third item</b></li></ul></main>`)
	page, err := htmldoc.Parse(t.Context(), raw, &htmldoc.ParseOptions{Name: "summary.htm"})
	if err != nil {
		t.Fatal(err)
	}
	ext := htmldoc.New(nil)

	// Tables: package, Page, Extractor
	for _, fn := range []func(...htmldoc.Option) ([]htmldoc.Table, error){
		func(o ...htmldoc.Option) ([]htmldoc.Table, error) { return htmldoc.Tables(t.Context(), raw, o...) },
		func(o ...htmldoc.Option) ([]htmldoc.Table, error) { return page.Tables(t.Context(), o...) },
		func(o ...htmldoc.Option) ([]htmldoc.Table, error) { return ext.Tables(t.Context(), raw, o...) },
	} {
		tables, err := fn(htmldoc.WithMainContent(), htmldoc.WithTableLabels(true), htmldoc.WithIncludeHTML(true))
		if err != nil || len(tables) != 1 {
			t.Fatalf("Tables = %+v, %v", tables, err)
		}
		if tables[0].Label != "Summary" || tables[0].CSV != "Metric,FY24\nRevenue,$100\n" || !strings.Contains(tables[0].HTML, "<table>") {
			t.Fatalf("unexpected table: %+v", tables[0])
		}
		minimal, err := fn(htmldoc.WithCleanMode(htmldoc.CleanMinimal))
		if err != nil || len(minimal) != 1 || minimal[0].ColCount != 3 {
			t.Fatalf("CleanMinimal = %+v, %v", minimal, err)
		}
		preview, err := fn(htmldoc.WithPreviewOnly(true), htmldoc.WithPreviewRows(1))
		if err != nil || len(preview) != 1 || preview[0].CSV != "" || preview[0].CSVPreview != "Metric,FY24" {
			t.Fatalf("PreviewOnly = %+v, %v", preview, err)
		}
		custom, err := fn(htmldoc.WithLabelFunc(func(_ context.Context, e htmldoc.Element, rows htmldoc.RowsView) string {
			if e.Tag() != "table" || rows.NumRows() != 2 || rows.NumCols() != 2 {
				t.Errorf("unexpected hook input: tag=%s %dx%d", e.Tag(), rows.NumRows(), rows.NumCols())
			}
			return "Custom"
		}))
		if err != nil || len(custom) != 1 || custom[0].Label != "Custom" {
			t.Fatalf("WithLabelFunc = %+v, %v", custom, err)
		}
	}

	// MaxLinks(0) rejects any link; MaxLinks(-1) allows unlimited links.
	linked := []byte(`<table><tr><td><a href="/1">A</a></td><td>1</td></tr><tr><td>B</td><td>2</td></tr></table>`)
	if tables, err := htmldoc.Tables(t.Context(), linked, htmldoc.WithMaxLinks(0)); err != nil || len(tables) != 0 {
		t.Fatalf("WithMaxLinks(0) = %+v, %v", tables, err)
	}
	if tables, err := htmldoc.Tables(t.Context(), linked, htmldoc.WithMaxLinks(-1)); err != nil || len(tables) != 1 {
		t.Fatalf("WithMaxLinks(-1) = %+v, %v", tables, err)
	}

	// Records: package, Page, Extractor
	for _, fn := range []func(...htmldoc.Option) ([]htmldoc.RecordGroup, error){
		func(o ...htmldoc.Option) ([]htmldoc.RecordGroup, error) {
			return htmldoc.Records(t.Context(), raw, o...)
		},
		func(o ...htmldoc.Option) ([]htmldoc.RecordGroup, error) { return page.Records(t.Context(), o...) },
		func(o ...htmldoc.Option) ([]htmldoc.RecordGroup, error) { return ext.Records(t.Context(), raw, o...) },
	} {
		groups, err := fn(htmldoc.WithMaxRecordGroups(5), htmldoc.WithPreviewRecords(2), htmldoc.WithIncludeHTML(true))
		if err != nil || len(groups) != 1 {
			t.Fatalf("Records = %+v, %v", groups, err)
		}
		if groups[0].RecordCount != 3 || len(groups[0].Preview) != 2 || groups[0].Label != "First item" || groups[0].RecordClasses != "card" || !strings.Contains(groups[0].Preview[0].HTML, "<li") {
			t.Fatalf("unexpected record group: %+v", groups[0])
		}
	}

	// SourceMap: package, Page, Extractor
	for _, fn := range []func(...htmldoc.Option) (*htmldoc.SourceMap, error){
		func(o ...htmldoc.Option) (*htmldoc.SourceMap, error) {
			return htmldoc.ParseSourceMap(t.Context(), raw, o...)
		},
		func(o ...htmldoc.Option) (*htmldoc.SourceMap, error) { return page.SourceMap(t.Context(), o...) },
		func(o ...htmldoc.Option) (*htmldoc.SourceMap, error) { return ext.SourceMap(t.Context(), raw, o...) },
	} {
		sm, err := fn(htmldoc.WithMainContent())
		if err != nil || !strings.HasPrefix(sm.Text, "Summary\n") {
			t.Fatalf("SourceMap = %+v, %v", sm, err)
		}
		ranges, err := sm.NodeRanges(0, len("Summary"))
		if err != nil || len(ranges) != 1 {
			t.Fatalf("NodeRanges = %+v, %v", ranges, err)
		}
		txt, ok := sm.NodeText(ranges[0].NodeID)
		if !ok || txt != "Summary" {
			t.Fatalf("NodeText = %q, %v", txt, ok)
		}
	}
}

func TestPlainTextAPIErrors(t *testing.T) {
	raw := []byte("<p>text</p>")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if text, err := htmldoc.PlainText(ctx, raw); text != "" || !errors.Is(err, context.Canceled) {
		t.Fatal(text, err)
	}
	if text, err := htmldoc.PlainText(t.Context(), raw, htmldoc.WithSelector("table")); text != "" || !errors.Is(err, htmldoc.ErrScopeNotFound) {
		t.Fatal(text, err)
	}
	if text, err := htmldoc.PlainText(t.Context(), nil); text != "" || !errors.Is(err, htmldoc.ErrEmptyHTML) {
		t.Fatal(text, err)
	}
	page, err := htmldoc.Parse(t.Context(), raw, &htmldoc.ParseOptions{Limits: htmldoc.Limits{MaxOutputBytes: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if text, err := page.PlainText(t.Context()); text != "" || !errors.Is(err, htmldoc.ErrOutputTooLarge) {
		t.Fatal(text, err)
	}
}
