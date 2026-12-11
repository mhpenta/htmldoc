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
		p := projectText(d.Text)
		d.projection = &p
	}
	return *d.projection
}

func projectText(text string) projection {
	p := projection{}
	var b strings.Builder
	lastSpace := false
	for start, r := range text {
		end := start + utf8.RuneLen(r)
		n := normalizedRune(r)
		if n == ' ' && lastSpace {
			p.ends[len(p.ends)-1] = end
			continue
		}
		encoded := string(n)
		b.WriteString(encoded)
		for range len(encoded) {
			p.starts = append(p.starts, start)
			p.ends = append(p.ends, end)
		}
		lastSpace = n == ' '
	}
	p.text = b.String()
	return sentenceProjection(p)
}

// Only sentence-like boundaries may disappear. Never turn adjacent paragraphs
// containing "1" and "0" into "10", or concatenate two words into a new word.
func sentenceProjection(base projection) projection {
	p := projection{}
	var b strings.Builder
	for i, r := range base.text {
		omit := false
		if r == ' ' && i > 0 && i+1 < len(base.text) {
			previous, _ := utf8.DecodeLastRuneInString(base.text[:i])
			next, _ := utf8.DecodeRuneInString(base.text[i+1:])
			if strings.ContainsRune(".!?;:", previous) && (unicode.IsLetter(next) || strings.ContainsRune("\"'‘’“”", next)) {
				omit = true
			}
		}
		if omit {
			continue
		}
		length := utf8.RuneLen(r)
		b.WriteRune(r)
		p.starts = append(p.starts, base.starts[i:i+length]...)
		p.ends = append(p.ends, base.ends[i:i+length]...)
	}
	p.text = b.String()
	return p
}

// Normalize applies the anchor projection rules (smart-quote folding,
// whitespace collapsing, and sentence-boundary space elision) to s.
func Normalize(s string) string {
	return projectText(s).text
}

// Hash returns a lowercase hex SHA-256 fingerprint of the document's normalized
// visible text. Formatting or excluded chrome changes do not affect the hash.
func (d *Document) Hash() string {
	if d.hash == "" {
		d.hash = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(d.project().text))))
	}
	return d.hash
}

// Resolve locates a unique exact match for quote (disambiguated by optional
// prefix and suffix) after formatting normalization. No case folding, stemming,
// word edits, or fuzzy matching are performed.
func (d *Document) Resolve(quote, prefix, suffix string) (Match, error) {
	if !utf8.ValidString(quote+prefix+suffix) || len(quote) > MaxQuoteBytes || len(prefix) > MaxContextBytes || len(suffix) > MaxContextBytes {
		return Match{}, fmt.Errorf("%w: quote or context exceeds limits", ErrInvalid)
	}
	query := strings.Trim(Normalize(quote), " ")
	if query == "" {
		return Match{}, fmt.Errorf("%w: quote must not be empty", ErrInvalid)
	}
	before, after := strings.Trim(Normalize(prefix), " "), strings.Trim(Normalize(suffix), " ")
	candidates := map[Match]bool{}
	found := false
	p := d.project()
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
	before, after := []rune(d.Text[:m.Start]), []rune(d.Text[m.End:])
	for size := 96; size <= MaxContextBytes/4; size *= 2 {
		a := Anchor{
			Version:        Version,
			Quote:          d.Text[m.Start:m.End],
			Prefix:         string(before[max(0, len(before)-size):]),
			Suffix:         string(after[:min(size, len(after))]),
			SourceTextHash: d.Hash(),
		}
		resolved, resolveErr := d.Resolve(a.Quote, a.Prefix, a.Suffix)
		if resolveErr == nil && resolved == m {
			return a, m, nil
		}
	}
	return Anchor{}, Match{}, fmt.Errorf("%w: occurrence needs more surrounding context", ErrAmbiguous)
}
