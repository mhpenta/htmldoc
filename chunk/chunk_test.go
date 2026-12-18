package chunk_test

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc"
	"github.com/mhpenta/htmldoc/chunk"
	"github.com/sentencizer/sentencizer"
)

func rejoin(chunks []chunk.Chunk) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestFromTextPreservesSource(t *testing.T) {
	text := "  CFO: We recorded €2.5M in services cost of sales. Consistent with guidance.\r\n" +
		"\r\nAnalyst:\tWas growth <5% in R&D? 📈\nSee <b>notes</b> &amp; details.  "
	chunks := chunk.FromText(text, chunk.Options{TargetBytes: 35})
	if len(chunks) < 2 || !strings.Contains(chunks[0].Text, "services cost of sales.") {
		t.Fatalf("expected a complete first sentence, got %+v", chunks)
	}
	if got := rejoin(chunks); got != text {
		t.Fatalf("rejoined text = %q, want %q", got, text)
	}
	end := 0
	for _, c := range chunks {
		if c.Start != end || c.End <= c.Start || c.End > len(text) ||
			!utf8.ValidString(c.Text) || text[c.Start:c.End] != c.Text {
			t.Fatalf("invalid chunk at byte %d: %+v", end, c)
		}
		end = c.End
	}
}

func TestFromTextLineBoundaries(t *testing.T) {
	const line = "Speaker without punctuation\r\n"
	text := strings.Repeat(line, 4)
	chunks := chunk.FromText(text, chunk.Options{TargetBytes: 2 * len(line)})
	if len(chunks) != 2 || chunks[0].Text != line+line || chunks[1].Text != line+line {
		t.Fatalf("expected two lines per chunk, got %+v", chunks)
	}

	const first = "First sentence. Second sentence.\n"
	const last = "Final line"
	opts := chunk.Options{TargetBytes: 5, BlockOnly: true}
	chunks = chunk.FromText(first+last, opts)
	if len(chunks) != 2 || chunks[0].Text != first || chunks[1].Text != last {
		t.Fatalf("block-only chunks = %+v", chunks)
	}
}

func TestFromTextSentenceBoundaries(t *testing.T) {
	const text = "First sentence. Second sentence.\nThird sentence.\n  \t"
	chunks := chunk.FromText(text, chunk.Options{TargetBytes: 5})
	want := []string{"First sentence.", "Second sentence.", "Third sentence."}
	if len(chunks) != len(want) || rejoin(chunks) != text {
		t.Fatalf("sentence chunks = %+v", chunks)
	}
	for i, c := range chunks {
		if strings.TrimSpace(c.Text) != want[i] {
			t.Fatalf("chunk %d = %q, want %q", i, c.Text, want[i])
		}
	}
}

func TestFromTextBlankAndWhole(t *testing.T) {
	for _, text := range []string{"", " \t\r\n\u00a0"} {
		if got := chunk.FromText(text, chunk.Options{TargetBytes: 1}); got != nil {
			t.Fatalf("blank text returned %+v", got)
		}
	}
	const text = "  First.\nSecond.\n"
	want := []chunk.Chunk{{Text: text, End: len(text)}}
	if got := chunk.FromText(text, chunk.Options{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("whole text = %+v, want %+v", got, want)
	}
}

func TestChunksKeepSentenceAcrossInlineMarkup(t *testing.T) {
	raw := []byte(`<ix:header>hidden XBRL</ix:header><p>` + strings.Repeat("Prior disclosure. ", 37) +
		`<span>Variable consideration is estimated at contract inception and updated each</span>` +
		`<span> reporting period.</span> Next sentence.</p>`)

	chunks, err := chunk.FromHTML(t.Context(), raw, nil, htmldoc.ScopeBody(), chunk.Options{
		TargetBytes: 700,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 {
		t.Fatalf("len(chunks) = %d, want 2: %+v", len(chunks), chunks)
	}
	if !strings.Contains(chunks[0].Text, "updated each reporting period.") {
		t.Fatalf("first chunk split sentence: %q", chunks[0].Text)
	}
	if strings.TrimSpace(chunks[1].Text) != "Next sentence." {
		t.Fatalf("second chunk = %q, want Next sentence.", chunks[1].Text)
	}
	if strings.Contains(rejoin(chunks), "hidden XBRL") {
		t.Fatalf("hidden XBRL leaked into chunks")
	}
}

func TestChunksPreserveTextOffsetsAndTableRows(t *testing.T) {
	raw := []byte(`<h2>Revenue</h2><div><p>Cerebras Inc. reported €24.6 billion. ` +
		"We updated each\nreporting period. A third sentence follows." +
		`</p></div><table><tr><td>OpenAI</td><td>$26.1B</td></tr><tr><td>Other</td><td>😀</td></tr></table>`)

	sm, err := htmldoc.ParseSourceMap(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	chunks := chunk.SourceMap(sm, chunk.Options{
		TargetBytes: 20,
	})
	if len(chunks) <= 3 {
		t.Fatalf("expected >3 chunks, got %d", len(chunks))
	}
	if got := rejoin(chunks); got != sm.Text {
		t.Fatalf("rejoined text mismatch:\ngot:  %q\nwant: %q", got, sm.Text)
	}
	end := 0
	for _, c := range chunks {
		if c.Start != end {
			t.Fatalf("chunk start=%d want=%d", c.Start, end)
		}
		if sm.Text[c.Start:c.End] != c.Text {
			t.Fatalf("chunk slice mismatch for [%d:%d]", c.Start, c.End)
		}
		end = c.End
	}
	if end != len(sm.Text) {
		t.Fatalf("final end=%d want=%d", end, len(sm.Text))
	}

	var sawProse, sawRow, sawWrapped bool
	for _, c := range chunks {
		if strings.Contains(c.Text, "Cerebras Inc. reported €24.6 billion.") {
			sawProse = true
		}
		if strings.Contains(c.Text, "OpenAI\n$26.1B") {
			sawRow = true
		}
		if strings.Contains(c.Text, "We updated each\nreporting period.") {
			sawWrapped = true
		}
	}
	if !sawProse || !sawRow || !sawWrapped {
		t.Fatalf("missing preserved units: prose=%v row=%v wrapped=%v", sawProse, sawRow, sawWrapped)
	}
}

func TestChunksBlockOnlyMalformedFallbackAndParallel(t *testing.T) {
	raw := []byte(`<p>First paragraph. Second sentence.</p><p>Third paragraph.</p>`)
	sm, err := htmldoc.ParseSourceMap(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}

	// BlockOnly splits cleanly at block boundaries without sentence splitting.
	blockChunks := chunk.SourceMap(sm, chunk.Options{TargetBytes: 10, BlockOnly: true})
	if len(blockChunks) != 2 || rejoin(blockChunks) != sm.Text {
		t.Fatalf("block-only chunks = %+v", blockChunks)
	}

	// Default sentencizer splits inside the first paragraph at sentence boundaries.
	sentChunks := chunk.SourceMap(sm, chunk.Options{TargetBytes: 10})
	if len(sentChunks) != 3 || rejoin(sentChunks) != sm.Text {
		t.Fatalf("sentence chunks = %+v", sentChunks)
	}

	// Malformed custom splitter falls back to block boundary.
	badChunks := chunk.SourceMap(sm, chunk.Options{
		TargetBytes: 10,
		Splitter: func(text string) []chunk.Span {
			return []chunk.Span{{Start: 0, End: 1}}
		},
	})
	if len(badChunks) != 2 || rejoin(badChunks) != sm.Text {
		t.Fatalf("bad splitter fallback chunks = %+v", badChunks)
	}

	// Non-positive TargetBytes returns single chunk.
	whole := chunk.SourceMap(sm, chunk.Options{})
	if len(whole) != 1 || whole[0].Text != sm.Text || whole[0].Start != 0 || whole[0].End != len(sm.Text) {
		t.Fatalf("whole chunk = %+v", whole)
	}

	// Nil / whitespace-only source map returns nil.
	if got := chunk.SourceMap(nil, chunk.Options{TargetBytes: 10}); got != nil {
		t.Fatalf("nil SourceMap returned %+v", got)
	}
	if got := chunk.SourceMap(&htmldoc.SourceMap{Text: " \n\t\u00a0"}, chunk.Options{TargetBytes: 10}); got != nil {
		t.Fatalf("whitespace SourceMap returned %+v", got)
	}

	// Concurrent safety under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				got := chunk.SourceMap(sm, chunk.Options{TargetBytes: 10})
				if len(got) != 3 || rejoin(got) != sm.Text {
					t.Errorf("concurrent chunks = %+v", got)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestDefaultSplitterSkipParity(t *testing.T) {
	var b strings.Builder
	b.WriteString("<body>")
	for i := range 25 {
		b.WriteString("<h3>Note ")
		b.WriteString(strings.Repeat("A", i%5+1))
		b.WriteString("</h3><p>Short intro.</p>")
		b.WriteString("<p>Revenue grew 18.4% year over year to $1,240.5 million. ")
		b.WriteString("Operating margin expanded by 210 bps in Q3 FY2025. ")
		b.WriteString("Management expects continued momentum across North America and EMEA.</p>")
		if i%5 == 0 {
			b.WriteString("<table><tr><td>Period</td><td>2025</td><td>2024</td></tr><tr><td>Revenue</td><td>$1,240</td><td>$1,048</td></tr></table>")
		}
	}
	b.WriteString("</body>")

	sm, err := htmldoc.ParseSourceMap(t.Context(), []byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	seg := sentencizer.NewSegmenter("en")
	fullSplitter := func(text string) []chunk.Span {
		raw := seg.TextSpans(text)
		out := make([]chunk.Span, len(raw))
		for i, s := range raw {
			out[i] = chunk.Span{Start: s.Start, End: s.End}
		}
		return out
	}
	for _, target := range []int{20, 200, 700, 2048} {
		got := chunk.SourceMap(sm, chunk.Options{TargetBytes: target})
		want := chunk.SourceMap(sm, chunk.Options{TargetBytes: target, Splitter: fullSplitter})
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("TargetBytes=%d: got %d chunks, want %d chunks", target, len(got), len(want))
		}
	}
}

func TestDefaultSplitterRecoversFromSentencizerRegexpPanic(t *testing.T) {
	// sentencizer v0.3.0 compiles an unescaped regex for abbreviations like "e.g"
	// where "." matches ")" in " E)G", then passes "E)G" back into regexp.MustCompile.
	raw := []byte(`<body><p>First paragraph before trigger.</p><p>Example e.g. malformed text E)G. followed by more text.</p><p>Final paragraph.</p></body>`)
	sm, err := htmldoc.ParseSourceMap(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	chunks := chunk.SourceMap(sm, chunk.Options{TargetBytes: 20})
	if len(chunks) == 0 {
		t.Fatal("expected non-empty chunks")
	}
	if got := rejoin(chunks); got != sm.Text {
		t.Fatalf("rejoined text mismatch:\ngot:  %q\nwant: %q", got, sm.Text)
	}
	end := 0
	for _, c := range chunks {
		if c.Start != end {
			t.Fatalf("chunk start=%d want=%d", c.Start, end)
		}
		if sm.Text[c.Start:c.End] != c.Text {
			t.Fatalf("chunk slice mismatch for [%d:%d]", c.Start, c.End)
		}
		end = c.End
	}
	if end != len(sm.Text) {
		t.Fatalf("final end=%d want=%d", end, len(sm.Text))
	}
}

func BenchmarkSourceMap(b *testing.B) {
	para := "<p>Revenue grew 18.4% year over year to $1,240.5 million. Operating margin expanded by 210 bps in Q3. Management expects continued momentum across enterprise accounts.</p>"
	tbl := "<table><tr><td>Metric</td><td>Q3 2025</td><td>Q3 2024</td></tr><tr><td>Revenue</td><td>$1,240</td><td>$1,048</td></tr></table>"
	raw := []byte("<body>" + strings.Repeat("<h3>Section</h3>"+para+para+tbl, 20) + "</body>")
	sm, err := htmldoc.ParseSourceMap(b.Context(), raw)
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		opts chunk.Options
	}{
		{"Target700", chunk.Options{TargetBytes: 700}},
		{"Target2048", chunk.Options{TargetBytes: 2048}},
		{"BlockOnly", chunk.Options{TargetBytes: 2048, BlockOnly: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if got := chunk.SourceMap(sm, tc.opts); len(got) == 0 {
					b.Fatal("empty chunks")
				}
			}
		})
	}
}
