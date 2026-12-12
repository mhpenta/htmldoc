package htmldoc

import (
	"context"
	"errors"
	"fmt"
	"html"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"github.com/mhpenta/htmldoc/csvutil"
	xhtml "golang.org/x/net/html"
)

const simple = "<table><tr><th>K</th><th>V</th></tr><tr><td>A</td><td>1</td></tr></table>"

func page(t testing.TB, raw string, limits Limits) *Page {
	t.Helper()
	p, err := Parse(t.Context(), []byte(raw), &ParseOptions{Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func runExtract(t testing.TB, p *Page, r Request) Result {
	t.Helper()
	out, err := p.Extract(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func both() Request { return Request{Tables: &TableOptions{}, Text: &TextOptions{}} }

func TestSharedExpansionAndLazyOutputs(t *testing.T) {
	p := page(t, simple, Limits{MaxExpandedBytes: 68})
	for _, tc := range []struct {
		req  Request
		want workCounts
	}{
		{both(), workCounts{1, 1, 0}}, {Request{Text: &TextOptions{TablesAsProse: true}}, workCounts{}},
		{Request{SourceMap: true}, workCounts{}}, {Request{Records: &RecordOptions{}, TableRules: TableRules{DivGrids: true}}, workCounts{}},
		{Request{Tables: &TableOptions{PreviewOnly: true}}, workCounts{1, 0, 0}},
		{Request{Tables: &TableOptions{IncludeHTML: true}}, workCounts{1, 1, 1}},
	} {
		q := extraction{Tree: p.dom, limits: p.limits, ctx: t.Context(), req: tc.req, root: p.dom.Body}
		r, err := q.run(p.meta)
		if err != nil || q.stats != tc.want {
			t.Fatalf("work %+v want %+v, %v", q.stats, tc.want, err)
		}
		if tc.req.Text != nil && tc.req.Tables != nil {
			if r.Text != "K,V\nA,1" || r.Tables[0].CSV != r.Text+"\n" || q.expanded != 68 {
				t.Fatal(r, q.expanded)
			}
		}
		if tc.req.Tables != nil && tc.req.Tables.PreviewOnly {
			v := r.Tables[0]
			if v.Rows != nil || v.CSV != "" || v.CSVLength != 0 || v.CSVPreview != "K,V\nA,1" {
				t.Fatal(v)
			}
		}
	}
	for _, tc := range []struct {
		lim  Limits
		want error
	}{{Limits{MaxExpandedBytes: 67}, ErrTableTooLarge}, {Limits{MaxOutputBytes: 18}, ErrOutputTooLarge}} {
		r, err := page(t, simple, tc.lim).Extract(t.Context(), both())
		if !errors.Is(err, tc.want) || !reflect.DeepEqual(r, Result{}) {
			t.Fatal(r, err)
		}
		var tableErr *TableLimitError
		if errors.As(err, &tableErr) && (tableErr.TableID.Kind != TableHTML || tableErr.Reason != "expanded bytes") {
			t.Fatal(tableErr)
		}
	}
	r := runExtract(t, page(t, simple, Limits{MaxOutputBytes: 19}), both())
	if r.Tables[0].CSVLength != 8 {
		t.Fatal(r)
	}
}
func TestScopedVisibilityAndLabels(t *testing.T) {
	raw := "<h1 id='label'>Outside</h1><div hidden><section class='pick'>Draft" + simple + "</section></div><figure><figcaption>Outside figure</figcaption><section id='scope'><b id='label' hidden>X</b><b id='label'>First</b><b id='label'>Last</b>" + strings.Replace(simple, "<table>", "<table aria-labelledby='label'>", 1) + "</section></figure>"
	p := page(t, raw, Limits{})
	r := Request{Scope: ScopeSelector(".pick"), SourceMap: true, Tables: &TableOptions{IncludeHTML: true, IncludeLabel: true}, Text: &TextOptions{}, Records: &RecordOptions{}}
	out := runExtract(t, p, r)
	if out.Tables == nil || len(out.Tables) != 0 || out.Records == nil || out.Text != "" || out.SourceMap.Text != "" {
		t.Fatal(out)
	}
	r.Scope = ScopeSelector("#scope")
	out = runExtract(t, p, r)
	if out.Tables[0].Label != "First" || out.Tables[0].SourceNumber != 2 || out.Tables[0].PublishedNumber != 1 {
		t.Fatal(out.Tables)
	}
	r.Scope = ScopeSelector("#scope table")
	out = runExtract(t, p, r)
	if out.Tables[0].Label != "" || out.Tables[0].ID.NodeID != out.Meta.ScopeNodeID {
		t.Fatal(out)
	}
	for _, s := range []string{"", ".", "[", "section.missing"} {
		r.Scope = ScopeSelector(s)
		_, err := p.Extract(t.Context(), r)
		if !errors.Is(err, ErrInvalidOptions) && !errors.Is(err, ErrScopeNotFound) {
			t.Fatal(s, err)
		}
	}
}
func TestMainScoring(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"<main hidden>bad</main><article>A</article><main>B</main>", "B"},
		{"<div id=main><span hidden>" + strings.Repeat("x", 600) + "</span>abc</div><section>larger</section>", "larger"},
		{"<section>first</section><div class=content>equal</div>", "first"},
		{"<section>" + strings.Repeat("x", 510) + "</section><div class=content>" + strings.Repeat("é", 250) + "</div>", strings.Repeat("é", 250)},
	}
	for _, c := range cases {
		r := runExtract(t, page(t, c.raw, Limits{}), Request{Scope: ScopeMain(), Text: &TextOptions{}})
		if r.Text != c.want {
			t.Fatal(r.Text)
		}
	}
}
func TestNativeSpansAndHeaderEvidence(t *testing.T) {
	cases := []struct {
		rows, csv string
		h         int
	}{
		{"<tr><th>2024</th><th>Amount</th></tr><tr><td>2024</td><td></td></tr><tr><td>2023</td><td>10</td></tr>", "2024,Amount\n2024,\n2023,10\n", 1},
		{"<tr><th scope=row>North</th><td>Name</td></tr><tr><td>East</td><td>Name</td></tr>", "North,Name\nEast,Name\n", 0},
		{"<thead><tr><td colspan=2>Years</td></tr><tr><th>A</th><th>B</th></tr></thead><tr><td>100</td><td>%</td></tr>", "Years,Years\nA,B\n100,%\n", 2},
		{"<thead><tr><td></td><td>Rate</td></tr><tr><th>FY</th><th></th></tr></thead><tr><td>100</td><td>%</td></tr>", "Rate\nFY\n100%\n", 2},
		{"<tr><td colspan=2>A</td></tr><tr><td colspan=2>B</td></tr>", "A\nB\n", 1},
		{"<tr><th colspan=2>A</th></tr><tr><td>10</td><td>10</td></tr><tr><td>10</td><td>10</td></tr>", "A,A\n10,10\n10,10\n", 1},
		{"<tbody><tr><td>A</td><td rowspan=0>B</td><td>C</td></tr><tr hidden><td>ignore</td></tr><tr><td colspan=2>D</td></tr></tbody><tbody><tr><td>X</td><td>Y</td></tr></tbody>", "A,B,C,\n,B,D,D\nX,Y,,\n", 1},
	}
	for _, tc := range cases {
		r := runExtract(t, page(t, "<table>"+tc.rows+"</table>", Limits{}), both())
		if len(r.Tables) != 1 || r.Tables[0].CSV != tc.csv || r.Tables[0].HeaderRows != tc.h {
			t.Errorf("%s: %+v", tc.rows, r.Tables)
		}
	}
}
func TestIndentedLabelsPreserveIndependentColumns(t *testing.T) {
	const body = `<tr><td colspan="3">Revenue</td><td>20</td><td>20</td></tr>
<tr><td></td><td colspan="2">Expenses</td><td>10</td><td>10</td></tr>`
	for _, tc := range []struct {
		name, rows, csv string
		mode            CleanMode
	}{
		{"equal period values", body, "Revenue,20,20\nExpenses,10,10\n", CleanFinancial},
		{"keep minimal layout", body, "Revenue,Revenue,20,20\n,Expenses,10,10\n", CleanMinimal},
		{"spanning section title", "<tr><td colspan=3>Assets</td></tr><tr><td></td><td colspan=2>Cash</td><td>20</td><td>20</td></tr>",
			"Assets,,\nCash,20,20\n", CleanFinancial},
		{"two authored labels", "<tr><td>Bank</td><td colspan=2>Bank</td><td>5</td><td>5</td></tr>" + body,
			"Bank,Bank,5,5\nRevenue,Revenue,20,20\n,Expenses,10,10\n", CleanFinancial},
		{"separate column headings", "<thead><tr><th>Sector</th><th colspan=2>Issuer</th><th>Q1</th><th>Q2</th></tr></thead>" + body,
			"Sector,Issuer,Q1,Q2\nRevenue,Revenue,20,20\n,Expenses,10,10\n", CleanFinancial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "<table>" + tc.rows + "</table>"
			req := both()
			req.TableRules.Clean = tc.mode
			got := runExtract(t, page(t, raw, Limits{}), req)
			if len(got.Tables) != 1 || got.Tables[0].CSV != tc.csv {
				t.Fatalf("got %q, want %q", got.Text, tc.csv)
			}
		})
	}
}

func TestCurrencyColumnPreservesSeparatelyAuthoredEqualAmounts(t *testing.T) {
	const raw = `<table><tr><td>Price</td><td>$</td><td>10</td></tr>
<tr><td>Units</td><td>5</td><td>5</td></tr></table>`
	got := runExtract(t, page(t, raw, Limits{}), both())
	if len(got.Tables) != 1 || got.Tables[0].CSV != "Price,$,10\nUnits,5,5\n" {
		t.Fatalf("lost independently reported units: %q", got.Text)
	}
}

func TestNestedAndFilteredTables(t *testing.T) {
	links := strings.Repeat("<a>x</a>", 6)
	inner := strings.Replace(simple, "<table>", "<table><caption>Inside</caption>", 1)
	outer := "<table><tr><td>Before" + links + inner + "After</td></tr></table>"
	res := runExtract(t, page(t, outer, Limits{MaxExpandedBytes: 68}), both())
	if res.Text != "Beforexxxxxx\nInside\nK,V\nA,1\nAfter" || len(res.Tables) != 1 || res.Tables[0].SourceNumber != 2 || res.Tables[0].ParentID.Kind != TableHTML {
		t.Fatal(res.Tables, res.Text)
	}
	raw := strings.Replace(simple, "A</td>", "A<span hidden>"+links+"</span>"+inner+"</td>", 1)
	res = runExtract(t, page(t, raw, Limits{}), both())
	if len(res.Tables) != 2 || res.Tables[1].ParentID != res.Tables[0].ID || res.Tables[1].PublishedNumber != 2 || res.Text != "K,V\nA,1\nInside\nK,V\nA,1" {
		t.Fatal(res.Tables, res.Text)
	}
}
func TestGridRunsAndRecords(t *testing.T) {
	row := func(a, b string) string { return "<div><div>" + a + "</div><div>" + b + "</div></div>" }
	cards := func(last, href, hidden string) string {
		return "<ul><li class='X x a'><b>First company</b><i hidden>" + hidden + "</i></li><li class='A X'><b>Second company</b></li><li class='x a'><a href='" + href + "'>" + last + "</a></li></ul>"
	}
	listings := cards("Third company", "/a", "ONE") + cards("Third company", "/a", "TWO") + cards("Third company", "/b", "TWO") + cards("Fourth company", "/a", "TWO")
	raw := "<section>" + row("K", "V") + "<!-- split? --><div hidden>skip</div>" + row("A", "1") + "<p>Forecast</p>" + row("B", "2") + "</section>" + listings
	r := Request{TableRules: TableRules{DivGrids: true}, Text: &TextOptions{}, Tables: &TableOptions{IncludeHTML: true}, Records: &RecordOptions{PreviewRecords: 1, IncludeHTML: true}}
	out := runExtract(t, page(t, raw, Limits{}), r)
	if len(out.Tables) != 1 || out.Tables[0].ID.Kind != TableDivGrid || out.Tables[0].SourceNumber != 0 || out.Tables[0].PublishedNumber != 1 || out.Tables[0].HTML != row("K", "V")+row("A", "1") || !strings.HasPrefix(out.Text, "K,V\nA,1\nForecast\nB,2\n") {
		t.Fatal(out.Tables, out.Text)
	}
	if len(out.Records) != 3 {
		t.Fatal(out.Records)
	}
	for _, g := range out.Records {
		if g.RecordCount != 3 || len(g.Preview) != 1 || g.RecordClasses != "a.x" || g.Preview[0].Text != "First company" || strings.Contains(g.Preview[0].HTML, "hidden") {
			t.Fatal(g)
		}
	}
}
func TestSourceOffsetsIndependent(t *testing.T) {
	p := page(t, "<main><p>Caf&eacute; &amp; <b>🍵</b>.</p><p></p>"+simple+"<p>a\ufeff</p><p>b\u0085</p></main>", Limits{})
	r := both()
	r.SourceMap = true
	a := runExtract(t, p, r)
	r.TableRules.Delimiter = '\t'
	b := runExtract(t, p, r)
	d := a.SourceMap
	if !reflect.DeepEqual(d, b.SourceMap) || a.Text == b.Text {
		t.Fatal(d, b.SourceMap)
	}
	if d.Text != "Café & 🍵.\nK\nV\nA\n1\na\ufeffb\u0085\n" {
		t.Fatalf("%q", d.Text)
	}
	offset := 0
	for _, s := range d.Spans {
		if s.Start != offset {
			t.Fatal(s)
		}
		offset = s.End
		text, ok := d.NodeText(s.NodeID)
		if s.NodeID == 0 {
			if ok || d.Text[s.Start:s.End] != "\n" {
				t.Fatal(s)
			}
		} else if !ok || text != d.Text[s.Start:s.End] {
			t.Fatal(s)
		}
	}
	if offset != len(d.Text) {
		t.Fatal(offset)
	}
	start := strings.Index(d.Text, "&")
	ranges, err := d.NodeRanges(start, start+1)
	if err != nil || len(ranges) != 1 {
		t.Fatal(ranges, err)
	}
	v, _ := d.NodeText(ranges[0].NodeID)
	if v[ranges[0].Start:ranges[0].End] != "&" {
		t.Fatal(v)
	}
	if _, err = d.NodeRanges(4, 5); !errors.Is(err, ErrInvalidRange) {
		t.Fatal(err)
	}
	for _, block := range d.Blocks {
		if block.Parent >= 0 {
			parent := d.Blocks[block.Parent]
			if block.Start < parent.Start || block.End > parent.End || block.Parent >= block.Index {
				t.Fatal(block, parent)
			}
		}
	}
}
func TestInputAndCancellation(t *testing.T) {
	r := both()
	x := New(&ExtractorOptions{Limits: Limits{MaxInputBytes: 3}, MaxConcurrency: 1})
	for _, tc := range []struct {
		raw string
		err error
	}{{"    ", ErrHTMLTooLarge}, {"\xff", ErrInvalidUTF8}, {" \n", ErrEmptyHTML}} {
		_, err := x.Extract(t.Context(), []byte(tc.raw), nil, r)
		if !errors.Is(err, tc.err) {
			t.Fatal(err)
		}
	}
	if _, err := x.Extract(t.Context(), []byte("abc"), nil, r); err != nil {
		t.Fatal(err)
	}
	x.slots <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := x.Extract(ctx, []byte("a"), nil, r); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-x.slots
	if _, err := x.Extract(ctx, []byte("a"), nil, r); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	x = New(&ExtractorOptions{Timeout: time.Nanosecond})
	if _, err := x.Extract(t.Context(), []byte("<p/>"), nil, Request{Tables: &TableOptions{}}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	p := page(t, simple, Limits{MaxExpandedBytes: 68})
	if _, err := p.Extract(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			label := fmt.Sprint(i)
			r := both()
			r.Tables.IncludeLabel = true
			r.Tables.LabelFunc = func(ctx context.Context, e Element, v RowsView) string {
				if e.Tag() != "table" || v.Cell(1, 1) != "1" {
					t.Error(e.Tag(), v)
				}
				return label
			}
			res, err := p.Extract(t.Context(), r)
			if err != nil || res.Tables[0].Label != label {
				t.Error(err)
				return
			}
			res.Tables[0].Rows[1][1] = "mutated"
		})
	}
	wg.Wait()
	if r := runExtract(t, p, both()); r.Tables[0].Rows[1][1] != "1" {
		t.Fatal(r)
	}
}
func FuzzNodeRanges(f *testing.F) {
	f.Add("é &amp; 😀", 2, 4)
	f.Add("example", 0, 2)
	f.Fuzz(func(t *testing.T, input string, a, b int) {
		if !utf8.ValidString(input) || len(input) > 4096 {
			return
		}
		d := runExtract(t, page(t, "<p>"+input+"</p>", Limits{}), Request{SourceMap: true}).SourceMap
		ranges, err := d.NodeRanges(a, b)
		valid := a >= 0 && b > a && b <= len(d.Text) && utf8.RuneStart(d.Text[a]) && (b == len(d.Text) || utf8.RuneStart(d.Text[b]))
		if !valid {
			if !errors.Is(err, ErrInvalidRange) {
				t.Fatal(a, b, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range ranges {
			s, ok := d.NodeText(r.NodeID)
			if !ok || !utf8.ValidString(s[r.Start:r.End]) {
				t.Fatal(r)
			}
		}
	})
}
func FuzzSpans(f *testing.F) {
	f.Add("2", "0", "USD", ',')
	f.Add("-1", "999999999999999999", "market", '\t')
	f.Fuzz(func(t *testing.T, col, row, value string, delim rune) {
		if len(col)+len(row)+len(value) > 1024 {
			return
		}
		raw := fmt.Sprintf("<table><tr><td>x</td><td rowspan='%s'>1</td></tr><tr><td colspan='%s'>%s</td></tr></table>", html.EscapeString(row), html.EscapeString(col), html.EscapeString(value))
		r := Request{TableRules: TableRules{Delimiter: delim}, Tables: &TableOptions{KeepSingleRow: true}}
		p, err := Parse(t.Context(), []byte(raw), nil)
		if !utf8.ValidString(raw) {
			if !errors.Is(err, ErrInvalidUTF8) {
				t.Fatal(err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		out, err := p.Extract(t.Context(), r)
		if errors.Is(err, ErrInvalidOptions) || errors.Is(err, ErrTableTooLarge) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range out.Tables {
			got, err := csvutil.ParseWithDelimiter(v.CSV, delim)
			if err != nil || !reflect.DeepEqual(got, v.Rows) {
				t.Fatal(got, v.Rows, err)
			}
		}
	})
}

func TestSharedPercentKeepsOneSymbol(t *testing.T) {
	raw := "<table><tr><th>Metric</th><th colspan=2>Share</th></tr><tr><td>Unit</td><td colspan=2>%</td></tr><tr><td>North</td><td>60</td><td>%</td></tr></table>"
	out := runExtract(t, page(t, raw, Limits{}), both())
	if got := out.Tables[0].CSV; got != "Metric,Share\nUnit,%\nNorth,60%\n" {
		t.Fatalf("%q", got)
	}
}
func TestGridContainerLabels(t *testing.T) {
	row := "<div><div>Vessel</div><div>Port</div></div>"
	for _, tc := range []struct {
		inside, attr, scope string
		want                []string
	}{
		{"<h2>Heading</h2>" + strings.Repeat(row, 3), "aria-label='Active Vessels'", "", []string{"Active Vessels"}},
		{strings.Repeat(row, 3), "aria-labelledby='title' aria-label='Fallback'", "", []string{"Fleet"}},
		{strings.Repeat(row, 3), "aria-labelledby='title' aria-label='Fallback'", ".grid", []string{"Fallback"}},
		{strings.Repeat(row, 2) + "<p>New fleet</p>" + row, "aria-label='First fleet'", "", []string{"First fleet", "New fleet"}},
		{strings.Replace(row, "<div>", "<div aria-label='Row label'>", 1) + strings.Repeat(row, 2), "aria-label='Container'", "", []string{"Row label"}},
	} {
		raw := "<p id=title>Fleet</p><section class=grid " + tc.attr + ">" + tc.inside + "</section>"
		r := Request{TableRules: TableRules{DivGrids: true}, Tables: &TableOptions{KeepSingleRow: true, IncludeLabel: true}}
		if tc.scope != "" {
			r.Scope = ScopeSelector(tc.scope)
		}
		out := runExtract(t, page(t, raw, Limits{}), r)
		var got []string
		for _, table := range out.Tables {
			got = append(got, table.Label)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q want %q", tc.inside, got, tc.want)
		}
	}
}
func TestMultilineMarkdownImage(t *testing.T) {
	raw := "<p>See <img alt=' Line 1\n Line 2 ' src='  /chart.png\n' title='  First\n  chart '> now.</p>"
	out := runExtract(t, page(t, raw, Limits{}), Request{Text: &TextOptions{ImagesAsMarkdown: true}})
	if got := out.Text; got != "See ![Line 1 Line 2](/chart.png \"First chart\")\nnow." {
		t.Fatal(got)
	}
}
func TestNodeTextSurvivesPublicResultEdits(t *testing.T) {
	d := runExtract(t, page(t, "<p>A</p><p>B</p>", Limits{}), Request{SourceMap: true}).SourceMap
	id := d.Spans[2].NodeID
	d.Spans[2] = Span{}
	d.Text = ""
	if v, ok := d.NodeText(id); !ok || v != "B" {
		t.Fatal(v, ok)
	}
}

func TestFilteredHTMLPreservesRendererSemantics(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"<pre><i hidden>omit</i>\nfirst</pre>", "<pre>\n\nfirst</pre>"},
		{"<svg><g hidden></g><use xlink:href='#a&amp;b'/></svg>", `<svg><use xlink:href="#a&amp;b"></use></svg>`},
		{"<xmp>A <b>&amp;</xmp><!--ok--><i hidden>omit</i>", "<xmp>A <b>&amp;</xmp><!--ok-->"},
		{"<i hidden>omit</i><plaintext><b>&", "<plaintext><b>&"},
	} {
		p := page(t, "<article>"+tc.raw, Limits{})
		q := extraction{Tree: p.dom, ctx: t.Context()}
		var out strings.Builder
		if err := q.visibleHTML(&out, p.dom.Body.FirstChild); err != nil {
			t.Fatal(err)
		}
		want := "<article>" + tc.want
		if !strings.Contains(tc.raw, "<plaintext>") {
			want += "</article>"
		}
		if out.String() != want {
			t.Errorf("%q: got %q, want %q", tc.raw, out.String(), want)
		}
	}
}

func TestMainPatternParity(t *testing.T) {
	wantSel := cascadia.MustCompile("div.content,div.main-content,div.article,div.post,div.entry-content,div#content,div#main-content,div#main,div.post-content,section.content")
	raw := `<div></div>
		<div class="content"></div>
		<div class="foo	main-content bar"></div>
		<div class="Content"></div>
		<div id="main"></div>
		<div id="main-content"></div>
		<div id="content"></div>
		<div class="post-content"></div>
		<div class="entry-content"></div>
		<div class="article"></div>
		<div class="post"></div>
		<section class="content"></section>
		<section id="main"></section>
		<section class="article"></section>
		<article class="content"></article>`
	p := page(t, raw, Limits{})
	for _, v := range p.dom.Nodes[1:] {
		if v.Node.Type != xhtml.ElementNode {
			continue
		}
		if got, want := isMainPattern(v.Node), wantSel.Match(v.Node); got != want {
			t.Errorf("<%s %+v>: isMainPattern=%v, cascadia=%v", v.Node.Data, v.Node.Attr, got, want)
		}
	}
}

func TestOmitWhitespaceAcrossCommentsAndHiddenSiblings(t *testing.T) {
	// First space after <p>A</p><!-- note --> is omitted (prev non-comment is structural);
	// second space after <span hidden>x</span> is kept (prev visible sibling is the first text node).
	raw := `<div><p>A</p><!-- note --> <span hidden>x</span> <b>B</b></div>` +
		`<div><span>X</span><!-- note --> <i hidden>h</i> <span>Y</span></div>`
	p := page(t, raw, Limits{})
	res := runExtract(t, p, Request{Text: &TextOptions{}, SourceMap: true})
	if res.SourceMap.Text != "A\n B\nX  Y\n" {
		t.Fatalf("SourceMap.Text = %q, want %q", res.SourceMap.Text, "A\n B\nX  Y\n")
	}
	if res.Text != "A\nB\nX Y" {
		t.Fatalf("Text = %q, want %q", res.Text, "A\nB\nX Y")
	}
}
