package htmldoc_test

import (
	"compress/gzip"
	"io"
	"os"
	"testing"

	"github.com/mhpenta/htmldoc"
)

func readBenchFixture(b *testing.B, path string) []byte {
	b.Helper()
	f, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		b.Fatal(err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil {
		b.Fatal(err)
	}
	return raw
}

func BenchmarkParse(b *testing.B) {
	raw := readBenchFixture(b, "testdata/financial/celsius-2020-q3-filing.html.gz")
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := htmldoc.Parse(b.Context(), raw, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkExtract(b *testing.B) {
	raw := readBenchFixture(b, "testdata/financial/celsius-2020-q3-filing.html.gz")
	page, err := htmldoc.Parse(b.Context(), raw, nil)
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		req  htmldoc.Request
	}{
		{"PlainText", htmldoc.Request{Text: &htmldoc.TextOptions{}}},
		{"PlainTextProse", htmldoc.Request{Text: &htmldoc.TextOptions{TablesAsProse: true}}},
		{"PlainTextMain", htmldoc.Request{Scope: htmldoc.ScopeMain(), Text: &htmldoc.TextOptions{}}},
		{"Tables", htmldoc.Request{Tables: &htmldoc.TableOptions{}}},
		{"SourceMap", htmldoc.Request{SourceMap: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := page.Extract(b.Context(), tc.req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
