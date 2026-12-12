package tree

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestHiddenStyleEdgeCases(t *testing.T) {
	for _, tc := range []struct {
		style string
		want  bool
	}{
		{"", false},
		{"display:none", true},
		{"DISPLAY: NONE !IMPORTANT", true},
		{"color: red; visibility: hidden; font-size: 10pt", true},
		{"\u00a0display\u00a0:\u00a0none\u00a0", true},
		{"visibility: hidden !important", true},
		{"display: none !other", false},
		{"display: inline", false},
		{"visibility: visible", false},
		{"text-align: none", false},
		{"display-mode: none", false},
		{"font-family: 'Times New Roman'; padding-left: 4pt", false},
		{"no-colon; display:none", true},
	} {
		if got := hiddenStyle(tc.style); got != tc.want {
			t.Errorf("hiddenStyle(%q) = %v, want %v", tc.style, got, tc.want)
		}
	}
}

func TestTextIDBufReuseAndEdgeCases(t *testing.T) {
	pad := strings.Repeat(" ", 80)
	raw := "<table><tr>" +
		"<td>Revenue</td>" +
		"<td>  1,234  </td>" +
		"<td>a <i>b</i></td>" +
		"<td>a<i> b</i></td>" +
		"<td>a<i>b</i></td>" +
		"<td>&nbsp;</td>" +
		"<td>" + pad + "trimmed" + pad + "</td>" +
		"<td>café\u2009\t\nbar</td>" +
		"</tr></table>"
	root, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	dom, err := Index(t.Context(), root, Visibility{}.Exclusion())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Revenue", "1,234", "a b", "a b", "ab", "", "trimmed", "café bar"}
	var buf []byte
	var got []string
	for id := ID(1); int(id) < len(dom.Nodes); id++ {
		if Is(dom.Nodes[id].Node, "td") {
			got = append(got, dom.TextIDBuf(t.Context(), id, Cell, &buf))
		}
	}
	if len(got) != len(want) {
		t.Fatalf("got %d cells (%q), want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("cell %d = %q, want %q", i, got[i], want[i])
		}
	}
}
