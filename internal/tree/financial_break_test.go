package tree

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestFinancialBreakSpelling(t *testing.T) {
	const raw = `<p title="<br/>">&lt;br &#95;0&#95;&gt;</p>
<script>const sample = "<br/>"</script><!-- <br/> -->
<svg><desc><![CDATA[angle > and <br/>]]></desc></svg>
<table><tr><td>A<br>B<br/>C<BR/>D<br />E<br _0_>F</td></tr></table>`
	root, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	dom, _, err := Parse(t.Context(), []byte(raw), int64(len(raw)), Visibility{}.Exclusion())
	if err != nil {
		t.Fatal(err)
	}
	var want, got bytes.Buffer
	if err := html.Render(&want, root); err != nil {
		t.Fatal(err)
	}
	if err := html.Render(&got, dom.Nodes[1].Node); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) {
		t.Fatalf("HTML changed while recording breaks\n got %q\nwant %q", got.String(), want.String())
	}
	for _, v := range dom.Nodes {
		if Is(v.Node, "td") {
			if got := dom.Text(t.Context(), v.Node, FinancialCell); got != "AB CDEF" {
				t.Errorf("financial cell = %q, want %q", got, "AB CDEF")
			}
			if got := dom.Text(t.Context(), v.Node, Cell); got != "A B C D E F" {
				t.Errorf("minimal cell = %q, want %q", got, "A B C D E F")
			}
			return
		}
	}
	t.Fatal("missing table cell")
}
