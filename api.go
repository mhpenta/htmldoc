// Package htmldoc reads plaintext, tables, repeated records, and source maps
// from HTML.
package htmldoc

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"github.com/mhpenta/htmldoc/internal/tree"
)

const ExtractionVersion = 1

var (
	ErrInvalidOptions = errors.New("invalid extraction options")
	ErrEmptyHTML      = errors.New("empty HTML")
	ErrInvalidUTF8    = errors.New("invalid UTF-8")
	ErrHTMLTooLarge   = errors.New("HTML exceeds input limit")
	ErrParse          = errors.New("cannot parse HTML")
	ErrScopeNotFound  = errors.New("scope not found")
	ErrTableTooLarge  = errors.New("table exceeds expansion limit")
	ErrOutputTooLarge = errors.New("output exceeds limit")
	ErrInvalidRange   = errors.New("invalid source range")
)

// Limits applies independently to each extraction. Zero fields select defaults
// (10 MiB input, 64 MiB expanded cells, 64 MiB serialized output).
type Limits struct{ MaxInputBytes, MaxExpandedBytes, MaxOutputBytes int64 }

func (l Limits) defaults() Limits {
	if l.MaxInputBytes == 0 {
		l.MaxInputBytes = 10 << 20
	}
	if l.MaxExpandedBytes == 0 {
		l.MaxExpandedBytes = 64 << 20
	}
	if l.MaxOutputBytes == 0 {
		l.MaxOutputBytes = 64 << 20
	}
	return l
}

func (l Limits) valid() bool {
	return l.MaxInputBytes >= 0 && l.MaxExpandedBytes >= 0 && l.MaxOutputBytes >= 0
}

func (l Limits) withFallback(base Limits) Limits {
	if l.MaxInputBytes == 0 {
		l.MaxInputBytes = base.MaxInputBytes
	}
	if l.MaxExpandedBytes == 0 {
		l.MaxExpandedBytes = base.MaxExpandedBytes
	}
	if l.MaxOutputBytes == 0 {
		l.MaxOutputBytes = base.MaxOutputBytes
	}
	return l.defaults()
}

// Visibility fixes inherited exclusions at parse time. IncludeHidden relaxes
// hidden, aria-hidden and inline style exclusions.
type Visibility = tree.Visibility

// ParseOptions configures Parse and Extractor.Extract. A nil pointer uses defaults.
type ParseOptions struct {
	Name       string
	Visibility Visibility
	Limits     Limits
}

// ExtractorOptions configures an Extractor created with New. A nil pointer uses defaults.
type ExtractorOptions struct {
	Limits         Limits
	MaxConcurrency int
	Timeout        time.Duration
}

// Scope selects a region of the recovered document. Its zero value selects the body.
type Scope struct{ mode, css string }

// ScopeBody selects the document body (the default scope).
func ScopeBody() Scope { return Scope{} }

// ScopeMain selects the page's main content region.
func ScopeMain() Scope { return Scope{mode: "main"} }

// ScopeSelector selects the first element matching the CSS selector.
func ScopeSelector(css string) Scope { return Scope{mode: "selector", css: css} }

// String describes the requested scope. Metadata.ScopeNodeID identifies the resolved element.
func (s Scope) String() string {
	switch s.mode {
	case "selector":
		return s.css
	case "main":
		return "main"
	default:
		return "body"
	}
}

// CleanMode selects how extracted table grids are cleaned.
type CleanMode uint8

const (
	// CleanFinancial merges split financial columns (currency prefixes,
	// percent suffixes, closing parentheses, leading labels) and collapses
	// complementary adjacent rows.
	CleanFinancial CleanMode = iota
	// CleanMinimal drops empty rows and columns without merging financial columns.
	CleanMinimal
)

// TableRules controls table detection, link filtering, cleaning, and CSV formatting.
// It applies to inline CSV in plaintext, extracted tables, and div-grid claims.
// MaxLinks defaults to 5 when zero; a negative value disables the limit.
// Set NoLinks to reject tables containing any visible link.
type TableRules struct {
	DivGrids         bool
	MaxLinks         int
	NoLinks          bool
	Clean            CleanMode
	Delimiter        rune
	CellTextFallback func(context.Context, Element) string
}

// TextOptions configures normalized plaintext extraction.
type TextOptions struct{ TablesAsProse, ImagesAsMarkdown bool }

// TableOptions configures extracted Table results.
type TableOptions struct {
	KeepSingleRow, IncludeLabel, IncludeHTML, PreviewOnly bool
	PreviewRows                                           int // positive also adds a preview to full output
	LabelFunc                                             func(context.Context, Element, RowsView) string
}

// RecordOptions configures repeated non-table record discovery.
type RecordOptions struct {
	MaxGroups, PreviewRecords int
	IncludeHTML               bool
}

// Request selects outputs to extract together in one pass with shared Scope and TableRules.
type Request struct {
	Scope      Scope
	TableRules TableRules
	Text       *TextOptions
	Tables     *TableOptions
	Records    *RecordOptions
	SourceMap  bool
}

type NodeID = tree.ID

// Element exposes visible children, attributes, text and the page-local node ID.
type Element = tree.Element
type Recovery = tree.Recovery

type Metadata struct {
	ExtractionVersion int
	Name              string
	InputBytes        int
	Scope             Scope
	ScopeNodeID       NodeID
	Recovery          Recovery
}

// Result owns its slices. Requested collections are non-nil even when empty.
type Result struct {
	Meta      Metadata
	Text      string
	Tables    []Table
	Records   []RecordGroup
	SourceMap *SourceMap
}

type TableKind string

const (
	TableHTML    TableKind = "table"
	TableDivGrid TableKind = "grid"
)

// TableID identifies a table source within a parsed page. The zero value has no source.
type TableID struct {
	Kind   TableKind
	NodeID NodeID
}

type Table struct {
	ID, ParentID                 TableID
	SourceNumber                 int // One-based among all <table> elements in the parsed document. Zero for inferred grids.
	PublishedNumber              int // One-based position in the returned table slice.
	RowCount, ColCount           int
	HeaderRows                   int
	Rows                         [][]string
	CSV, CSVPreview, Label, HTML string
	CSVLength                    int
}

// RowsView provides read-only access to the rectangular grid supplied to LabelFunc.
type RowsView struct{ rows [][]string }

func (v RowsView) NumRows() int { return len(v.rows) }
func (v RowsView) NumCols() int {
	if len(v.rows) == 0 {
		return 0
	}
	return len(v.rows[0])
}
func (v RowsView) Cell(row, col int) string { return v.rows[row][col] }

type TableLimitError struct {
	TableID TableID
	Reason  string
	Limit   int64
}

func (e *TableLimitError) Error() string {
	return fmt.Sprintf("%v: %v (%s limit %d)", ErrTableTooLarge, e.TableID, e.Reason, e.Limit)
}
func (*TableLimitError) Unwrap() error { return ErrTableTooLarge }

type OutputLimitError struct {
	Output string
	Limit  int64
}

func (e *OutputLimitError) Error() string {
	return fmt.Sprintf("%v: %s (limit %d)", ErrOutputTooLarge, e.Output, e.Limit)
}
func (*OutputLimitError) Unwrap() error { return ErrOutputTooLarge }

func (r Request) validate() (cascadia.Selector, error) {
	if r.Text == nil && r.Tables == nil && r.Records == nil && !r.SourceMap {
		return nil, fmt.Errorf("%w: no outputs requested", ErrInvalidOptions)
	}
	p := r.TableRules
	if p.Clean > CleanMinimal || p.NoLinks && p.MaxLinks != 0 || !utf8.ValidRune(p.Delimiter) || p.Delimiter == '\r' || p.Delimiter == '\n' || p.Delimiter == '"' || p.Delimiter == utf8.RuneError {
		return nil, fmt.Errorf("%w: table rules", ErrInvalidOptions)
	}
	if r.Tables != nil && r.Tables.PreviewRows < 0 || r.Records != nil && (r.Records.MaxGroups < 0 || r.Records.PreviewRecords < 0) {
		return nil, fmt.Errorf("%w: negative output count", ErrInvalidOptions)
	}
	if r.Scope.mode == "selector" {
		selector, err := cascadia.Compile(r.Scope.css)
		if err != nil {
			return nil, fmt.Errorf("%w: selector %q: %w", ErrInvalidOptions, r.Scope.css, err)
		}
		return selector, nil
	}
	return nil, nil
}

type Extractor struct {
	slots chan struct{}
	opts  ExtractorOptions
}

// New creates a bounded extractor. A nil opts or zero fields allow four
// concurrent operations and give each admitted operation one minute.
func New(opts *ExtractorOptions) *Extractor {
	var cfg ExtractorOptions
	if opts != nil {
		cfg = *opts
	}
	if cfg.MaxConcurrency == 0 {
		cfg.MaxConcurrency = 4
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = time.Minute
	}
	cfg.Limits = cfg.Limits.defaults()
	return &Extractor{opts: cfg, slots: make(chan struct{}, max(cfg.MaxConcurrency, 0))}
}

// Extract parses raw HTML and extracts all outputs requested by req under e's
// concurrency, timeout, and size limits. Pass nil for opts to use defaults.
func (e *Extractor) Extract(ctx context.Context, raw []byte, opts *ParseOptions, req Request) (Result, error) {
	if e == nil || !e.opts.Limits.valid() || e.opts.MaxConcurrency <= 0 || e.opts.Timeout <= 0 {
		return Result{}, ErrInvalidOptions
	}
	var parseOpts ParseOptions
	if opts != nil {
		parseOpts = *opts
	}
	if !parseOpts.Limits.valid() {
		return Result{}, ErrInvalidOptions
	}
	parseOpts.Limits = parseOpts.Limits.withFallback(e.opts.Limits)
	if int64(len(raw)) > parseOpts.Limits.MaxInputBytes {
		return Result{}, ErrHTMLTooLarge
	}
	selector, err := req.validate()
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, e.opts.Timeout)
	defer cancel()
	p, err := Parse(ctx, raw, &parseOpts)
	if err != nil {
		return Result{}, err
	}
	return p.extract(ctx, req, selector)
}
