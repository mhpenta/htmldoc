package chunk_test

import (
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
	"github.com/mhpenta/htmldoc/chunk"
)

// simpleSentenceSplitter splits on ". " boundaries (ignoring "Inc. ") for
// dependency-free unit tests.
func simpleSentenceSplitter(text string) []chunk.Span {
	var spans []chunk.Span
	start := 0
	for start < len(text) && text[start] == ' ' {
		start++
	}
	for i := start; i < len(text); i++ {
		if text[i] == '.' && (i+1 == len(text) || text[i+1] == ' ') {
			if strings.HasSuffix(text[start:i+1], "Inc.") {
				continue
			}
			spans = append(spans, chunk.Span{Start: start, End: i + 1})
			start = i + 1
			for start < len(text) && text[start] == ' ' {
				start++
			}
			i = start - 1
		}
	}
	if start < len(text) {
		spans = append(spans, chunk.Span{Start: start, End: len(text)})
	}
	return spans
}

func rejoin(chunks []chunk.Chunk) string {
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestChunksKeepSentenceAcrossInlineMarkup(t *testing.T) {
	raw := []byte(`<ix:header>hidden XBRL</ix:header><p>` + strings.Repeat("Prior disclosure. ", 37) +
		`<span>Variable consideration is estimated at contract inception and updated each</span>` +
		`<span> reporting period.</span> Next sentence.</p>`)

	chunks, err := chunk.FromHTML(t.Context(), raw, nil, htmldoc.ScopeBody(), chunk.Options{
		TargetBytes: 700,
		Splitter:    simpleSentenceSplitter,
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
		Splitter:    simpleSentenceSplitter,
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

func TestChunksNilSplitterAndMalformedSpansFallback(t *testing.T) {
	raw := []byte(`<p>First paragraph. Second sentence.</p><p>Third paragraph.</p>`)
	sm, err := htmldoc.ParseSourceMap(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}

	// Nil splitter splits cleanly at block boundaries.
	blockChunks := chunk.SourceMap(sm, chunk.Options{TargetBytes: 10})
	if len(blockChunks) != 2 || rejoin(blockChunks) != sm.Text {
		t.Fatalf("nil splitter chunks = %+v", blockChunks)
	}

	// Malformed splitter (incomplete coverage / mid-rune) falls back to block boundary.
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
}
