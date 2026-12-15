// Package anchor creates and resolves versioned exact-quote anchors over an
// htmldoc.SourceMap.
//
// Positions are byte offsets into SourceMap.Text, matched after deterministic
// whitespace and typography normalization with no fuzzy matching, stemming, or
// case folding. The embedded quote_anchor.js implements the identical DOM walk
// and projection rules for browser highlighting.
package anchor

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc"
)

const (
	Version         = 1
	MaxQuoteBytes   = 32768
	MaxContextBytes = 8192
	MaxHTMLBytes    = 32 << 20
)

var (
	ErrInvalid   = errors.New("invalid_quote_anchor")
	ErrNotFound  = errors.New("quote_not_found")
	ErrAmbiguous = errors.New("quote_ambiguous")
	ErrContext   = errors.New("quote_context_mismatch")
)

// Anchor is a serializable exact-quote reference with surrounding context and a
// content hash of the normalized source document.
type Anchor struct {
	Version        int    `json:"version"`
	Quote          string `json:"quote"`
	Prefix         string `json:"prefix"`
	Suffix         string `json:"suffix"`
	SourceTextHash string `json:"source_text_hash"`
}

// Match is a half-open byte range [Start, End) into Document.Text.
type Match struct {
	Start, End int
}

// Options configures HTML parsing and scoping for FromHTML.
// When Limits.MaxInputBytes is zero, FromHTML defaults to MaxHTMLBytes (32 MiB).
type Options struct {
	Scope      htmldoc.Scope
	Visibility htmldoc.Visibility
	Limits     htmldoc.Limits
}

// Document adds quote creation and resolution to an htmldoc.SourceMap.
// Embedding *htmldoc.SourceMap exposes Text, Blocks, Spans, NodeRanges, and
// NodeText directly to callers.
type Document struct {
	*htmldoc.SourceMap
	projection *projection
	hash       string
}

// New wraps an already extracted htmldoc.SourceMap for quote anchoring without
// reparsing the source HTML.
func New(sm *htmldoc.SourceMap) (*Document, error) {
	if sm == nil {
		return nil, fmt.Errorf("%w: nil source map", ErrInvalid)
	}
	return &Document{SourceMap: sm}, nil
}

// FromHTML parses raw UTF-8 HTML using htmldoc and builds an anchor Document
// for the requested scope and visibility rules.
func FromHTML(ctx context.Context, data []byte, opts Options) (*Document, error) {
	limits := opts.Limits
	if limits.MaxInputBytes == 0 {
		limits.MaxInputBytes = MaxHTMLBytes
	}
	page, err := htmldoc.Parse(ctx, data, &htmldoc.ParseOptions{
		Visibility: opts.Visibility,
		Limits:     limits,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	sm, err := page.SourceMap(ctx, htmldoc.WithScope(opts.Scope))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return &Document{SourceMap: sm}, nil
}

type projection struct {
	text         string
	starts, ends []int
}

func normalizedRune(r rune) rune {
	if r == '‘' || r == '’' {
		return '\''
	}
	if r == '“' || r == '”' {
		return '"'
	}
	if htmldoc.IsWhitespace(r) {
		return ' '
	}
	return r
}

func (d *Document) project() projection {
	if d.projection == nil {
		p := projectText(d.Text, true, nil)
		d.projection = &p
	}
	return *d.projection
}

func isSentenceEnd(r rune) bool {
	return r == '.' || r == '!' || r == '?' || r == ';' || r == ':'
}

func isSentenceNext(r rune) bool {
	return r == '"' || r == '\'' || unicode.IsLetter(r)
}

// projectText normalizes quotes/whitespace and elides spaces at sentence-like
// boundaries in a single pass. Only sentence-like boundaries may disappear:
// adjacent paragraphs containing "1" and "0" never become "10", and two words
// are never concatenated.
func projectText(text string, trackOffsets bool, skip []int) projection {
	var b strings.Builder
	b.Grow(len(text))
	var starts, ends []int
	if trackOffsets {
		starts = make([]int, 0, len(text))
		ends = make([]int, 0, len(text))
	}
	var buf [utf8.UTFMax]byte
	pendingSpace := false
	spaceStart, spaceEnd := 0, 0
	hasPrev := false
	var prevRune rune

	for start := 0; start < len(text); {
		if len(skip) > 0 && start == skip[0] {
			skip = skip[1:]
			start++
			continue
		}
		var r rune
		var w int
		if b0 := text[start]; b0 < utf8.RuneSelf {
			r, w = rune(b0), 1
		} else {
			r, w = utf8.DecodeRuneInString(text[start:])
		}
		end := start + w
		n := normalizedRune(r)
		if n == ' ' {
			if !pendingSpace {
				pendingSpace = true
				spaceStart, spaceEnd = start, end
			} else {
				spaceEnd = end
			}
			start = end
			continue
		}
		if pendingSpace {
			if !(hasPrev && isSentenceEnd(prevRune) && isSentenceNext(n)) {
				b.WriteByte(' ')
				if trackOffsets {
					starts = append(starts, spaceStart)
					ends = append(ends, spaceEnd)
				}
			}
			pendingSpace = false
		}
		if n < utf8.RuneSelf {
			b.WriteByte(byte(n))
			if trackOffsets {
				starts = append(starts, start)
				ends = append(ends, end)
			}
		} else {
			ew := utf8.EncodeRune(buf[:], n)
			b.Write(buf[:ew])
			if trackOffsets {
				for range ew {
					starts = append(starts, start)
					ends = append(ends, end)
				}
			}
		}
		prevRune = n
		hasPrev = true
		start = end
	}
	if pendingSpace {
		b.WriteByte(' ')
		if trackOffsets {
			starts = append(starts, spaceStart)
			ends = append(ends, spaceEnd)
		}
	}
	return projection{text: b.String(), starts: starts, ends: ends}
}

// Normalize applies the anchor projection rules (smart-quote folding,
// whitespace collapsing, and sentence-boundary space elision) to s.
func Normalize(s string) string {
	return projectText(s, false, nil).text
}

// Hash returns a lowercase hex SHA-256 fingerprint of the document's normalized
// visible text. Formatting or excluded chrome changes do not affect the hash.
func (d *Document) Hash() string {
	if d.hash == "" {
		s := strings.TrimSpace(d.project().text)
		h := sha256.New()
		var buf [512]byte
		for len(s) > 0 {
			n := copy(buf[:], s)
			h.Write(buf[:n])
			s = s[n:]
		}
		d.hash = fmt.Sprintf("%x", h.Sum(nil))
	}
	return d.hash
}

func validInputs(quote, prefix, suffix string) bool {
	if utf8.ValidString(quote) && utf8.ValidString(prefix) && utf8.ValidString(suffix) {
		return true
	}
	return utf8.ValidString(quote + prefix + suffix)
}

func lastNRunes(s string, n int) string {
	i := len(s)
	for count := 0; count < n && i > 0; count++ {
		if s[i-1] < utf8.RuneSelf {
			i--
		} else {
			_, w := utf8.DecodeLastRuneInString(s[:i])
			i -= w
		}
	}
	return s[i:]
}

func firstNRunes(s string, n int) string {
	i := 0
	for count := 0; count < n && i < len(s); count++ {
		if s[i] < utf8.RuneSelf {
			i++
		} else {
			_, w := utf8.DecodeRuneInString(s[i:])
			i += w
		}
	}
	return s[:i]
}

// Resolve locates a unique exact match for quote (disambiguated by optional
// prefix and suffix) after formatting normalization. No case folding, stemming,
// word edits, or fuzzy matching are performed.
func (d *Document) Resolve(quote, prefix, suffix string) (Match, error) {
	if !validInputs(quote, prefix, suffix) || len(quote) > MaxQuoteBytes || len(prefix) > MaxContextBytes || len(suffix) > MaxContextBytes {
		return Match{}, fmt.Errorf("%w: quote or context exceeds limits", ErrInvalid)
	}
	query := strings.Trim(Normalize(quote), " ")
	if query == "" {
		return Match{}, fmt.Errorf("%w: quote must not be empty", ErrInvalid)
	}
	before, after := strings.Trim(Normalize(prefix), " "), strings.Trim(Normalize(suffix), " ")
	m, err := d.project().match(query, before, after)
	if err != ErrNotFound && err != ErrContext {
		return m, err
	}
	// Saved quotes or their context may predate superscript separation.
	// Skip only virtual inline spaces, retaining current source byte offsets.
	var skip []int
	for _, s := range d.Spans {
		if s.NodeID == 0 && s.Start >= 0 && s.Start < len(d.Text) && d.Text[s.Start] == ' ' {
			skip = append(skip, s.Start)
		}
	}
	if len(skip) > 0 {
		legacy, legacyErr := projectText(d.Text, true, skip).match(query, before, after)
		if legacyErr != ErrNotFound {
			return legacy, legacyErr
		}
	}
	return m, err
}

func (p projection) match(query, before, after string) (Match, error) {
	candidates := map[Match]bool{}
	found := false
	for from := 0; from <= len(p.text)-len(query); {
		relative := strings.Index(p.text[from:], query)
		if relative < 0 {
			break
		}
		start := from + relative
		end := start + len(query)
		found = true
		if (before == "" || strings.HasSuffix(strings.TrimRight(p.text[:start], " "), before)) &&
			(after == "" || strings.HasPrefix(strings.TrimLeft(p.text[end:], " "), after)) {
			candidates[Match{p.starts[start], p.ends[end-1]}] = true
		}
		from = start + 1
	}
	if len(candidates) > 1 {
		return Match{}, ErrAmbiguous
	}
	for candidate := range candidates {
		return candidate, nil
	}
	if found {
		return Match{}, ErrContext
	}
	return Match{}, ErrNotFound
}

// Create resolves quote and builds a self-contained Anchor with enough
// surrounding canonical context to re-resolve uniquely on future loads.
func (d *Document) Create(quote, prefix, suffix string) (Anchor, Match, error) {
	m, err := d.Resolve(quote, prefix, suffix)
	if err != nil {
		return Anchor{}, Match{}, err
	}
	if m.End-m.Start > MaxQuoteBytes {
		return Anchor{}, Match{}, fmt.Errorf("%w: source quote exceeds limit", ErrInvalid)
	}
	// Retain enough canonical context for this exact occurrence to be resolved
	// again. Context grows for repetitive documents instead of trusting index order.
	beforeText, afterText := d.Text[:m.Start], d.Text[m.End:]
	hash := d.Hash()
	for size := 96; size <= MaxContextBytes/4; size *= 2 {
		a := Anchor{
			Version:        Version,
			Quote:          d.Text[m.Start:m.End],
			Prefix:         lastNRunes(beforeText, size),
			Suffix:         firstNRunes(afterText, size),
			SourceTextHash: hash,
		}
		resolved, resolveErr := d.Resolve(a.Quote, a.Prefix, a.Suffix)
		if resolveErr == nil && resolved == m {
			return a, m, nil
		}
	}
	return Anchor{}, Match{}, fmt.Errorf("%w: occurrence needs more surrounding context", ErrAmbiguous)
}
