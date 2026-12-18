// Package chunk splits plain text or an htmldoc.SourceMap into contiguous
// chunks. HTML chunks preserve table rows and sentences across inline markup.
//
// Sentence boundaries default to github.com/sentencizer/sentencizer (English
// by default, configurable via Options.Language). For non-blank input,
// concatenating Chunk.Text reproduces the original text verbatim.
package chunk

import (
	"context"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc"
	"github.com/sentencizer/sentencizer"
)

// Span is a half-open UTF-8 byte range [Start, End) within a text block.
type Span struct {
	Start, End int
}

// SentenceSplitter segments a single prose block into ordered, non-overlapping
// sentence byte spans. Line breaks and tabs are normalized to same-width ASCII
// spaces before calling SentenceSplitter so source line wraps are not treated
// as sentence boundaries while byte offsets remain identical.
type SentenceSplitter func(text string) []Span

// Options configures chunk sizing and sentence segmentation.
type Options struct {
	// TargetBytes is the desired byte size before splitting at a sentence,
	// block or table-row boundary. Substantial tables may start a chunk early.
	// Tables up to three times the target stay intact. Larger tables keep
	// their leading headers with data. A non-positive target emits the
	// entire non-whitespace document as a single chunk.
	TargetBytes int
	// Language selects the sentencizer language code used when Splitter is nil
	// and BlockOnly is false. Defaults to "en".
	Language string
	// BlockOnly disables sentence segmentation and splits only at leaf block
	// and table-row boundaries.
	BlockOnly bool
	// Splitter optionally overrides the default sentencizer sentence segmenter.
	Splitter SentenceSplitter
}

// Chunk is a slice of the input text at UTF-8 byte offsets [Start, End).
type Chunk struct {
	Text       string
	Start, End int
}

var segmenterPools sync.Map // map[string]*sync.Pool

func segmenterPool(language string) *sync.Pool {
	if pool, ok := segmenterPools.Load(language); ok {
		return pool.(*sync.Pool)
	}
	lang := language
	created := &sync.Pool{
		New: func() any {
			return sentencizer.NewSegmenter(lang)
		},
	}
	actual, _ := segmenterPools.LoadOrStore(language, created)
	return actual.(*sync.Pool)
}

// hasSentencePunctuation returns false for pure-ASCII text containing none of
// '.', '!', or '?'. Non-ASCII text returns true so unicode terminators (e.g.
// '。', '！', '？', '…') still go through sentencizer.
func hasSentencePunctuation(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= utf8.RuneSelf {
			return true
		}
		if b == '.' || b == '!' || b == '?' {
			return true
		}
	}
	return false
}

func defaultSplitter(language string) SentenceSplitter {
	if language == "" {
		language = "en"
	}
	pool := segmenterPool(language)
	return func(text string) (spans []Span) {
		if !hasSentencePunctuation(text) {
			return []Span{{Start: 0, End: len(text)}}
		}
		seg := pool.Get().(sentencizer.Segmenter)
		defer pool.Put(seg)
		defer func() {
			if recover() != nil {
				// sentencizer v0.3.0 compiles an unescaped regex from matched
				// abbreviation text (e.g. " E)G." matched against "e.g") and can
				// panic in regexp.MustCompile. Returning nil falls back to keeping
				// the whole block intact with exact SourceMap byte offsets.
				spans = nil
			}
		}()
		raw := seg.TextSpans(text)
		spans = make([]Span, len(raw))
		for i, s := range raw {
			spans[i] = Span{Start: s.Start, End: s.End}
		}
		return spans
	}
}

// FromHTML parses raw UTF-8 HTML with htmldoc, builds its SourceMap for scope,
// and chunks it according to opts.
func FromHTML(ctx context.Context, raw []byte, parseOpts *htmldoc.ParseOptions, scope htmldoc.Scope, opts Options) ([]Chunk, error) {
	page, err := htmldoc.Parse(ctx, raw, parseOpts)
	if err != nil {
		return nil, err
	}
	sm, err := page.SourceMap(ctx, htmldoc.WithScope(scope))
	if err != nil {
		return nil, err
	}
	return SourceMap(sm, opts), nil
}

// FromText chunks plain UTF-8 text without parsing HTML. Each line is a prose
// block, so line breaks are eligible boundaries even without punctuation.
// BlockOnly limits splits to line breaks. All whitespace, including CRLF,
// is preserved in the original byte ranges. Blank input returns nil.
func FromText(text string, opts Options) []Chunk {
	return split(text, opts, nil)
}

func isAllWhitespace(s string) bool {
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b == ' ' || (b >= '\t' && b <= '\r') {
				i++
				continue
			}
			return false
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if !htmldoc.IsWhitespace(r) {
			return false
		}
		i += w
	}
	return true
}

// SourceMap splits sm into contiguous chunks preserving sentence boundaries
// (using sentencizer by default) and whole table rows. Returns nil when sm is
// nil or contains only whitespace.
func SourceMap(sm *htmldoc.SourceMap, opts Options) []Chunk {
	if sm == nil {
		return nil
	}
	return split(sm.Text, opts, sm)
}

// split uses the source map's block boundaries for HTML and line boundaries
// for plain text. Both paths emit slices of the original text.
func split(text string, opts Options, sm *htmldoc.SourceMap) []Chunk {
	if isAllWhitespace(text) {
		return nil
	}
	if opts.TargetBytes <= 0 {
		return []Chunk{{Text: text, Start: 0, End: len(text)}}
	}

	useDefault := !opts.BlockOnly && opts.Splitter == nil
	splitter := opts.Splitter
	if opts.BlockOnly {
		splitter = nil
	}

	var chunks []Chunk
	chunkStart := 0
	emit := func(end int) {
		chunks = append(chunks, Chunk{Text: text[chunkStart:end], Start: chunkStart, End: end})
		chunkStart = end
	}
	addBoundary := func(end int) {
		if end-chunkStart >= opts.TargetBytes {
			emit(end)
		}
	}
	splitBlock := func(block string, offset int) {
		// Built-in sentencizer spans always satisfy span.End <= len(block), so
		// blocks ending before chunkStart+TargetBytes can never trigger a split.
		if useDefault && offset+len(block)-chunkStart < opts.TargetBytes {
			return
		}
		if useDefault && splitter == nil {
			splitter = defaultSplitter(opts.Language)
		}
		addSentenceBoundaries(splitter, block, offset, addBoundary)
	}

	if sm == nil {
		offset := 0
		for line := range strings.Lines(text) {
			splitBlock(line, offset)
			offset += len(line)
		}
		return finishChunks(chunks, text, chunkStart)
	}

	// Process leaf prose blocks and whole table rows in source order. Text
	// between blocks (including separators) remains part of the same stream.
	cursor, tableEnd := 0, 0
	for index, block := range sm.Blocks {
		if block.Start < cursor || block.Start == block.End {
			continue
		}
		if block.Kind == htmldoc.BlockTable && block.Start >= tableEnd {
			splitBlock(text[cursor:block.Start], cursor)
			tableEnd = block.End
			// Keep a short introductory heading with its table, but don't
			// fill the start of a substantial table chunk with prior prose.
			lead := text[chunkStart:block.Start]
			if tableEnd-block.Start >= opts.TargetBytes && len(lead) >= opts.TargetBytes/3 && !isAllWhitespace(lead) {
				emit(block.Start)
			}
			cursor = tablePrefixEnd(sm, index, opts.TargetBytes)
			addBoundary(cursor)
			continue
		}
		inTable := block.Start < tableEnd
		if inTable && block.Tag != "tr" {
			continue
		}
		if !inTable && index+1 < len(sm.Blocks) && sm.Blocks[index+1].Parent == index {
			continue
		}
		splitBlock(text[cursor:block.Start], cursor)
		if inTable {
			addBoundary(block.End)
		} else {
			splitBlock(text[block.Start:block.End], block.Start)
		}
		cursor = block.End
	}
	splitBlock(text[cursor:], cursor)
	return finishChunks(chunks, text, chunkStart)
}

// Keep any trailing whitespace with the previous chunk.
func finishChunks(chunks []Chunk, text string, start int) []Chunk {
	if start == len(text) {
		return chunks
	}
	if len(chunks) > 0 && isAllWhitespace(text[start:]) {
		last := &chunks[len(chunks)-1]
		last.Text = text[last.Start:]
		last.End = len(text)
		return chunks
	}
	return append(chunks, Chunk{Text: text[start:], Start: start, End: len(text)})
}

var lineWhitespace = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")

func addSentenceBoundaries(splitter SentenceSplitter, block string, offset int, add func(int)) {
	if isAllWhitespace(block) {
		return
	}
	if splitter == nil {
		add(offset + len(block))
		return
	}
	// Source line wraps are not sentence boundaries. Use same-width spaces for
	// detection and slice the original extracted text when writing chunks.
	text := block
	if strings.ContainsAny(block, "\r\n\t") {
		text = lineWhitespace.Replace(block)
	}
	spans := splitter(text)
	previous := 0
	for _, span := range spans {
		if span.Start < previous || span.End <= span.Start || span.End > len(text) ||
			!utf8.RuneStart(text[span.Start]) || (span.End < len(text) && !utf8.RuneStart(text[span.End])) ||
			!isAllWhitespace(text[previous:span.Start]) {
			add(offset + len(block))
			return
		}
		previous = span.End
	}
	if !isAllWhitespace(text[previous:]) {
		// Keep the entire block if the splitter failed to cover trailing text.
		add(offset + len(block))
		return
	}
	for _, span := range spans {
		add(offset + span.End)
	}
}
