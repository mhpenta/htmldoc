package htmldoc_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
)

func TestNumericSuperscriptBoundaries(t *testing.T) {
	for _, tc := range []struct{ html, want string }{
		{`<font style="font-size:12pt">Q4 2026 Guidance</font><font style="font-size:7.8pt;position:relative;top:-4.2pt;vertical-align:baseline">2</font>`, "Q4 2026 Guidance 2"},
		{`Revenue<sup><a href="#n">12</a></sup>rose.`, "Revenue 12 rose."},
		{`Café<span style="Vertical-Align: SUPER !important">1</span>, €50<sup>3</sup>.`, "Café 1, €50 3."},
		{`<sup>3</sup>Notes<sup>4</sup><sup>5</sup>`, "3 Notes 4 5"},
		{`EPS <sup>1</sup> per share`, "EPS 1 per share"},
		{`<b>Net</b><!--x--><span hidden>hidden</span><sup>2</sup>.`, "Net 2."},
		{`Revenue<sup hidden>1</sup>Growth`, "RevenueGrowth"},
		{`Annual<sup>(1)</sup> 1<sup>st</sup> March`, "Annual(1) 1st March"},
		{`Q<span>4</span> FY<font>2026</font> B2B H100 SOX404`, "Q4 FY2026 B2B H100 SOX404"},
		{`H<span style="position:relative;top:2pt">2</span>O CO<sub>2</sub>`, "H2O CO2"},
		{`Q<span style="position:absolute;top:-1px">4</span>`, "Q4"},
		{`Q<span style="position:relative;top:-0.0pt">4</span>`, "Q4"},
		{`Net<sup>1</sup></p><p>Income`, "Net 1\nIncome"},
	} {
		raw := []byte("<p>" + tc.html + "</p>")
		sm, err := htmldoc.ParseSourceMap(t.Context(), raw)
		if err != nil || sm.Text != tc.want+"\n" {
			t.Errorf("SourceMap(%s) = %+v, %v, want %q", tc.html, sm, err, tc.want+"\n")
		}
		text, err := htmldoc.PlainText(t.Context(), raw)
		if err != nil || text != tc.want {
			t.Errorf("PlainText(%s) = %q, %v, want %q", tc.html, text, err, tc.want)
		}
	}
}

func TestSuperscriptSourceRangesAndBudget(t *testing.T) {
	raw := []byte("<p>Café<sup>12</sup>rose</p>")
	sm, err := htmldoc.ParseSourceMap(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []string
	for _, span := range sm.Spans {
		text := sm.Text[span.Start:span.End]
		if span.NodeID == 0 {
			ranges, err := sm.NodeRanges(span.Start, span.End)
			if err != nil || len(ranges) != 0 || (text != " " && text != "\n") {
				t.Fatalf("invalid virtual separator %q: %+v %v", text, ranges, err)
			}
		} else if original, ok := sm.NodeText(span.NodeID); !ok || original != text {
			t.Fatalf("source node %d = %q, want %q", span.NodeID, original, text)
		}
	}
	ranges, err := sm.NodeRanges(0, len(sm.Text))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range ranges {
		s, _ := sm.NodeText(r.NodeID)
		nodes = append(nodes, s[r.Start:r.End])
	}
	if got := strings.Join(nodes, "|"); got != "Café|12|rose" {
		t.Fatal(got)
	}
	p, err := htmldoc.Parse(t.Context(), raw, &htmldoc.ParseOptions{
		Limits: htmldoc.Limits{MaxOutputBytes: int64(len(sm.Text) - 1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.SourceMap(t.Context()); !errors.Is(err, htmldoc.ErrOutputTooLarge) {
		t.Fatalf("expected output limit, got %v", err)
	}
}
