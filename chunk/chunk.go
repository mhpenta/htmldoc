// Package chunk splits an htmldoc.SourceMap into byte-offset chunks that
// preserve whole table rows and whole sentences across inline markup.
//
// Sentence boundaries default to github.com/sentencizer/sentencizer (English
// by default, configurable via Options.Language). Concatenating Chunk.Text
// across all returned chunks reproduces SourceMap.Text verbatim, and
// Chunk.Start/Chunk.End are exact UTF-8 byte offsets into SourceMap.Text.
package chunk

import (
	"context"
	"strings"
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
	// TargetBytes is the minimum byte size before emitting a chunk at the next
	// eligible sentence, block, or table-row boundary. A non-positive value
	// emits the entire non-whitespace document as a single chunk.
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

// Chunk is a contiguous slice of SourceMap.Text with exact byte offsets.
type Chunk struct {
	Text       string
	Start, End int
}

func defaultSplitter(language string) SentenceSplitter {
	if language == "" {
		language = "en"
	}
	segmenter := sentencizer.NewSegmenter(language)
	return func(text string) []Span {
		raw := segmenter.TextSpans(text)
		spans := make([]Span, len(raw))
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
	if sm == nil || isAllWhitespace(sm.Text) {
		return nil
	}
	if opts.TargetBytes <= 0 {
		return []Chunk{{Text: sm.Text, Start: 0, End: len(sm.Text)}}
	}

	useDefault := !opts.BlockOnly && opts.Splitter == nil
	splitter := opts.Splitter
	if opts.BlockOnly {
		splitter = nil
	}

	var chunks []Chunk
	chunkStart := 0
	addBoundary := func(end int) {
		if end-chunkStart >= opts.TargetBytes {
			chunks = append(chunks, Chunk{
				Text:  sm.Text[chunkStart:end],
				Start: chunkStart,
				End:   end,
			})
			chunkStart = end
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

	// Process leaf prose blocks and whole table rows in source order. Text
	// between blocks (including separators) remains part of the same stream.
	cursor, tableEnd := 0, 0
	for index, block := range sm.Blocks {
		if block.Start < cursor || block.Start == block.End {
			continue
		}
		if block.Kind == htmldoc.BlockTable && block.Start >= tableEnd {
			tableEnd = block.End
			continue
		}
		inTable := block.Start < tableEnd
		if inTable && block.Tag != "tr" {
			continue
		}
		if !inTable && index+1 < len(sm.Blocks) && sm.Blocks[index+1].Parent == index {
			continue
		}
		splitBlock(sm.Text[cursor:block.Start], cursor)
		if inTable {
			addBoundary(block.End)
		} else {
			splitBlock(sm.Text[block.Start:block.End], block.Start)
		}
		cursor = block.End
	}
	splitBlock(sm.Text[cursor:], cursor)

	if chunkStart < len(sm.Text) {
		if len(chunks) > 0 && isAllWhitespace(sm.Text[chunkStart:]) {
			last := len(chunks) - 1
			start := chunks[last].Start
			chunks[last] = Chunk{
				Text:  sm.Text[start:],
				Start: start,
				End:   len(sm.Text),
			}
		} else {
			chunks = append(chunks, Chunk{
				Text:  sm.Text[chunkStart:],
				Start: chunkStart,
				End:   len(sm.Text),
			})
		}
	}
	return chunks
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
