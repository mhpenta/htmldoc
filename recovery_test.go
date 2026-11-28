package htmldoc

import (
	"context"
	"errors"
	"html"
	"strings"
	"testing"
)

func TestRecoveryAndBoundaries(t *testing.T) {
	deep := func(s string) string { return strings.Repeat("<div>", 600) + s + strings.Repeat("</div>", 600) }
	cases := []struct {
		input, want string
		rec         Recovery
		fail        bool
	}{
		{deep("<section class=omit>Private</section><p>Public</p>"), "Public", Recovery{FlattenedNesting: true}, false},
		{strings.Repeat("<br>", 410) + "<section id=target>Public</section>" + deep("end"), "Public", Recovery{FlattenedNesting: true}, false},
		{strings.Repeat("<x:context/>", 600) + "<p>OK</p>", "OK", Recovery{FlattenedNesting: true}, false},
		{"<p>One</p><ix:header>" + strings.Repeat("<x:c/>", 600) + "</ix:header><p>Two</p>", "One\nTwo", Recovery{RemovedXBRLHeaders: true}, false},
		{"<ix:header>" + strings.Repeat("<x:c/>", 600) + "</ix:header>" + deep("End"), "End", Recovery{RemovedXBRLHeaders: true, FlattenedNesting: true}, false},
		{strings.Repeat("<unknown>", 600) + "X" + strings.Repeat("</unknown>", 600), "", Recovery{}, true},
		{strings.Repeat("<div hidden>", 600) + "X" + strings.Repeat("</div>", 600), "", Recovery{}, true},
		{deep("<section hidden><b>private</section></b>") + "<p>After</p>", "After", Recovery{FlattenedNesting: true}, false},
		// The dropped div closes with its hidden section; the stray </div> then
		// closes an outer div, as it does in the HTML parser.
		{deep("<section hidden><div>bad</section></div>") + "<p>After</p>", "After", Recovery{FlattenedNesting: true}, false},
	}
	for i, c := range cases {
		p, err := Parse(t.Context(), []byte(c.input), &ParseOptions{Visibility: Visibility{ExcludeClasses: []string{"omit"}}})
		if c.fail {
			if !errors.Is(err, ErrParse) {
				t.Fatalf("case %d: %v", i, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		r := both()
		if i == 1 {
			r.Scope = ScopeSelector("#target")
		}
		out := runExtract(t, p, r)
		if out.Text != c.want || out.Meta.Recovery != c.rec {
			t.Fatalf("case %d: %q, %+v", i, out.Text, out.Meta.Recovery)
		}
	}
}
func FuzzRecovery(f *testing.F) {
	f.Add(uint16(600), "funds & earnings", true)
	f.Add(uint16(511), "résumé", false)
	f.Fuzz(func(t *testing.T, depth uint16, value string, header bool) {
		if len(value) > 4096 {
			return
		}
		count := int(depth % 800)
		raw := strings.Repeat("<br><div>", count) + "<div hidden>SECRET</div><p>" + html.EscapeString(strings.ToValidUTF8(value, "")) + "</p>" + strings.Repeat("</div>", count)
		if header {
			raw = "<ix:header>" + strings.Repeat("<x:context/>", 520) + "</ix:header>" + raw
		}
		p := page(t, raw, Limits{})
		r := runExtract(t, p, Request{SourceMap: true})
		if strings.Contains(r.SourceMap.Text, "SECRET") && !strings.Contains(value, "SECRET") {
			t.Fatal("hidden boundary lost")
		}
	})
}
func TestWidgetAndDrawerOwnership(t *testing.T) {
	drawer := "<div><p>extra</p><p>" + strings.Repeat("<a>detail</a>", 7) + "</p><img src=ignored></div>"
	row := func(label, year string) string {
		return "<div><div>" + label + "</div><div><i data-year='" + year + "'></i></div>" + drawer + "</div>"
	}
	raw := "<main><div><div>Legend</div><div>Only</div><div>Here</div></div>" + row("Alpha", "2024") + row("Beta", "2025") + row("Gamma", "2026") + "</main>"
	calls := 0
	r := both()
	r.TableRules.DivGrids = true
	r.TableRules.CellTextFallback = func(ctx context.Context, e Element) string {
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		calls++
		for _, child := range e.Children() {
			if value, ok := child.Attr("data-year"); ok {
				return value
			}
		}
		return ""
	}
	out := runExtract(t, page(t, raw, Limits{}), r)
	if calls != 3 || len(out.Tables) != 1 || out.Text != "Legend\nOnly\nHere\nAlpha,2024\nBeta,2025\nGamma,2026" {
		t.Fatal(calls, out.Tables, out.Text)
	}
	r.Text.TablesAsProse = true
	out = runExtract(t, page(t, raw, Limits{}), r)
	if !strings.Contains(out.Text, "detail") {
		t.Fatal(out.Text)
	}
}
func TestIncludeHiddenAndReadOnlyHooks(t *testing.T) {
	opts := ParseOptions{Visibility: Visibility{IncludeHidden: true, ExcludeClasses: []string{"omit"}}}
	raw := "<section hidden><i aria-hidden=true>A</i><b style='DISPLAY:none!important'>B</b><button>bad</button><span class=omit>bad</span>" + simple + "</section>"
	p, err := Parse(t.Context(), []byte(raw), &opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.Visibility.ExcludeClasses[0] = "other"
	var retained RowsView
	r := both()
	r.Tables.IncludeLabel = true
	r.Tables.LabelFunc = func(_ context.Context, e Element, rows RowsView) string { retained = rows; return e.Text() }
	out := runExtract(t, p, r)
	out.Tables[0].Rows[0][0] = "changed"
	if out.Text != "AB\nK,V\nA,1" || retained.Cell(0, 0) != "K" || out.Tables[0].Label != "K V A 1" {
		t.Fatal(out.Text, out.Tables, retained)
	}
}

func TestRecoverOptionalEndTags(t *testing.T) {
	for _, tc := range []struct{ html, want string }{
		{"<p hidden>secret<p>public", "public"},
		{"<ul><li hidden>secret<li>one<li>two</ul>", "one\ntwo"},
		{"<dl><dt hidden>secret<dd>one<dt>two</dl>", "one\ntwo"},
		{"<p hidden>secret<section>public</section>", "public"},
		{"<p hidden><span>secret</span><div>public</div>", "public"},
		{"<ul><li hidden>secret<ul><li>also secret</ul><li>public</ul>", "public"},
		{"<select hidden><option>secret<option>also secret</select><p>public", "public"},
		{strings.Repeat("<p>x", 450) + "<section id=end>y</section>", strings.Repeat("x\n", 450) + "y"},
	} {
		raw := strings.Repeat("<div>", 600) + tc.html + strings.Repeat("</div>", 600)
		p, err := Parse(t.Context(), []byte(raw), nil)
		if err != nil {
			t.Errorf("%.75s: %v", tc.html, err)
			continue
		}
		out := runExtract(t, p, Request{Text: &TextOptions{}})
		if out.Text != tc.want {
			t.Errorf("%.75s: got %.75q", tc.html, out.Text)
		}
	}
}
func TestStripExplicitXBRLHeaderWithOptionalEnd(t *testing.T) {
	raw := "<p>before</p><ix:header>" + strings.Repeat("<x:context/>", 600) + "<p>private</ix:header><p>after</p>"
	r := runExtract(t, page(t, raw, Limits{}), Request{Text: &TextOptions{}})
	if r.Text != "before\nafter" || !r.Meta.Recovery.RemovedXBRLHeaders {
		t.Fatal(r.Text, r.Meta.Recovery)
	}
}

func TestRecoveryIgnoresEndTagAcrossTableScope(t *testing.T) {
	// The HTML parser ignores </div> inside a cell when the div is outside the
	// table, so "still private" stays inside the hidden paragraph.
	raw := strings.Repeat("<div>", 600) + "<table><tr><td><p hidden>private</div>still private</td><td>public</td></tr></table>" + strings.Repeat("</div>", 599)
	r := runExtract(t, page(t, raw, Limits{}), Request{Text: &TextOptions{}})
	if r.Text != "public" || !r.Meta.Recovery.FlattenedNesting {
		t.Fatal(r.Text, r.Meta.Recovery)
	}
}

func TestHTMLClassTokensInExclusionsAndHooks(t *testing.T) {
	raw := "<p class='omit\u00a0entry'>Keep</p><p class='entry\fomit'>Hide</p>" +
		strings.Replace(simple, "<table>", "<table class='one\u00a0two CAP\tthree'>", 1)
	p, err := Parse(t.Context(), []byte(raw), &ParseOptions{Visibility: Visibility{ExcludeClasses: []string{"omit"}}})
	if err != nil {
		t.Fatal(err)
	}
	req := both()
	req.Tables.IncludeLabel = true
	req.Tables.LabelFunc = func(_ context.Context, e Element, _ RowsView) string {
		if !e.HasClass("one\u00a0two") || !e.HasClass("three") || !e.HasClass("CAP") || e.HasClass("cap") || e.HasClass("one") || e.HasClass("") {
			t.Error("incorrect class match")
		}
		return "Classes"
	}
	result := runExtract(t, p, req)
	if result.Text != "Keep\nK,V\nA,1" || result.Tables[0].Label != "Classes" {
		t.Fatal(result.Text, result.Tables)
	}
}

func TestCrossingHeaderBoundaryIsRetained(t *testing.T) {
	// The first close belongs to an excluded ancestor outside the header.
	// Removing the header would also remove that close and move the boundary.
	raw := "<section hidden><ix:header>" + strings.Repeat("<x:c/>", 600) + "</section></ix:header><p>after</p>"
	r := runExtract(t, page(t, raw, Limits{}), Request{Text: &TextOptions{}})
	if r.Text != "after" || r.Meta.Recovery != (Recovery{FlattenedNesting: true}) {
		t.Fatal(r.Text, r.Meta.Recovery)
	}
}
