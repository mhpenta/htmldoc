package htmldoc_test

import (
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
)

// Sloppy markup must not be rejected once the document is deep enough to
// need flattening.
func TestRecoveryAcceptsSloppyMarkup(t *testing.T) {
	deep := strings.Repeat("<div>", 600) + "DEEP" + strings.Repeat("</div>", 600)
	at450 := func(s string) string {
		return "<html><body>" + strings.Repeat("<div>", 450) + s + strings.Repeat("<div>", 150) + "x" + strings.Repeat("</div>", 600) + "</body></html>"
	}
	for _, tc := range []struct{ name, html, want string }{
		{"unclosed head", "<html><head><title>T</title><body><p>Intro</p>" + deep + "</body></html>", "Intro\nDEEP"},
		{"misnested inline", at450("<b><font>bold</b> after</font>"), "bold afterx"},
		{"unclosed font in cells", at450("<table><tr><td><font size=2>Revenue</td><td><font>100</td></tr></table>"), "Revenue,100\nx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := htmldoc.PlainText(t.Context(), []byte(tc.html), htmldoc.WithKeepSingleRow(true))
			if err != nil || got != tc.want {
				t.Fatalf("PlainText = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A uniform grid keeps a column whose cells happen to look like drawers.
func TestUniformGridKeepsDescriptiveColumn(t *testing.T) {
	row := func(name, price string) string {
		return "<div><div>" + name + "</div><div>" + price + "</div><div><p>Ships worldwide in two days.</p><p>Includes warranty.</p><p>Returns accepted.</p></div></div>"
	}
	raw := "<div>" + row("Alpha", "$10") + row("Beta", "$20") + row("Gamma", "$30") + "</div>"
	got, err := htmldoc.PlainText(t.Context(), []byte(raw), htmldoc.WithDivGrids(true))
	desc := ",Ships worldwide in two days. Includes warranty. Returns accepted."
	if want := "Alpha,$10" + desc + "\nBeta,$20" + desc + "\nGamma,$30" + desc; err != nil || got != want {
		t.Fatalf("PlainText = %q, %v; want %q", got, err, want)
	}
}

// A Markdown image is its own block and never runs into adjacent words.
func TestMarkdownImageIsABlock(t *testing.T) {
	raw := `<p>Text <img src="a.png" alt="A"> more</p><div>Pre<img src="b.png">Post</div>`
	got, err := htmldoc.PlainText(t.Context(), []byte(raw), htmldoc.WithImagesAsMarkdown(true))
	if want := "Text ![A](a.png)\nmore\nPre\n![](b.png)\nPost"; err != nil || got != want {
		t.Fatalf("PlainText = %q, %v; want %q", got, err, want)
	}
}
