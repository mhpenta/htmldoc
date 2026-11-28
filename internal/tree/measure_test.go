package tree

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestTextLengthsMatchVisibleText(t *testing.T) {
	raw := "<main><section>   <i>A</i><span>é 🍵</span>\t<i></i> B<br>C</section>" +
		"<div>left<i> \u2009 </i><b>right</b><p></p>end</div>" +
		"<p>ab<i>c</i><b hidden>ignored</b>de<!--skip--><a>f</a></p></main>"
	root, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	dom, err := Index(t.Context(), root, Visibility{}.Exclusion())
	if err != nil {
		t.Fatal(err)
	}
	first := dom.IDs[dom.Body]
	lengths, err := dom.TextLengths(t.Context(), dom.Body)
	if err != nil {
		t.Fatal(err)
	}
	for i, size := range lengths {
		n := dom.Nodes[int(first)+i].Node
		if want := len(dom.Text(t.Context(), n, Heuristic)); size != want {
			t.Errorf("%s at %d: measured %d bytes, want %d", n.Data, int(first)+i, size, want)
		}
	}
}
