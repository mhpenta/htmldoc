package htmldoc

import (
	"strings"
	"testing"
)

// Extract from a parsed page to isolate record scoring and visible-HTML hashing.
func BenchmarkRecords(b *testing.B) {
	deep := strings.Repeat("<div><b>First item</b><i>Second item</i>", 180) + "<span>Deep item</span>" + strings.Repeat("</div>", 180)
	card := "<li><b>Card title</b><span hidden>private</span><div>" + strings.Repeat("<span>visible content</span>", 300) + "</div></li>"
	for _, tc := range []struct{ name, raw string }{{"nested candidates", deep}, {"hidden card descendants", "<ul>" + strings.Repeat(card, 16) + "</ul>"}} {
		b.Run(tc.name, func(b *testing.B) {
			p := page(b, tc.raw, Limits{})
			req := Request{Records: &RecordOptions{PreviewRecords: 1}}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := p.Extract(b.Context(), req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
