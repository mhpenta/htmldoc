package htmldoc

import "context"

// Option configures a call to PlainText, Tables, Records, ParseSourceMap,
// or the matching methods on Page and Extractor.
type Option func(*callConfig)

type callConfig struct {
	scope   Scope
	text    TextOptions
	rules   TableRules
	tables  TableOptions
	records RecordOptions
}

func applyOptions(opts []Option) callConfig {
	var c callConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// WithScope sets the region of the document to extract from.
func WithScope(scope Scope) Option {
	return func(c *callConfig) { c.scope = scope }
}

// WithMainContent scopes extraction to the page's main content region.
func WithMainContent() Option {
	return func(c *callConfig) { c.scope = ScopeMain() }
}

// WithSelector scopes extraction to the first element matching the CSS selector.
func WithSelector(css string) Option {
	return func(c *callConfig) { c.scope = ScopeSelector(css) }
}

// WithImagesAsMarkdown controls whether images appear as Markdown in plaintext.
func WithImagesAsMarkdown(enabled bool) Option {
	return func(c *callConfig) { c.text.ImagesAsMarkdown = enabled }
}

// WithCSVTables controls whether eligible tables appear as inline CSV in plaintext.
// The default is true.
func WithCSVTables(enabled bool) Option {
	return func(c *callConfig) { c.text.TablesAsProse = !enabled }
}

// WithoutCSVTables reads table cells as ordinary prose in document order.
func WithoutCSVTables() Option { return WithCSVTables(false) }

// WithCSVDelimiter sets the field separator for CSV output. The default is ','.
func WithCSVDelimiter(delimiter rune) Option {
	return func(c *callConfig) { c.rules.Delimiter = delimiter }
}

// WithDivGrids enables or disables detection of tables built from repeated div elements.
func WithDivGrids(enabled bool) Option {
	return func(c *callConfig) { c.rules.DivGrids = enabled }
}

// WithCleanMode selects the table cleaning profile (CleanFinancial or CleanMinimal).
func WithCleanMode(mode CleanMode) Option {
	return func(c *callConfig) { c.rules.Clean = mode }
}

// WithMaxLinks sets the maximum number of own visible links allowed in a table.
// Zero rejects tables with any link; a negative value disables the limit.
func WithMaxLinks(limit int) Option {
	return func(c *callConfig) {
		if limit == 0 {
			c.rules.NoLinks = true
			c.rules.MaxLinks = 0
		} else {
			c.rules.NoLinks = false
			c.rules.MaxLinks = limit
		}
	}
}

// WithTableLabels controls whether extracted tables include a semantic or preceding-context label.
func WithTableLabels(enabled bool) Option {
	return func(c *callConfig) { c.tables.IncludeLabel = enabled }
}

// WithLabelFunc sets a custom table-labeling hook and enables table labels when fn is non-nil.
func WithLabelFunc(fn func(context.Context, Element, RowsView) string) Option {
	return func(c *callConfig) {
		c.tables.LabelFunc = fn
		if fn != nil {
			c.tables.IncludeLabel = true
		}
	}
}

// WithPreviewOnly omits full Rows and CSV on extracted tables, returning only CSVPreview.
func WithPreviewOnly(enabled bool) Option {
	return func(c *callConfig) { c.tables.PreviewOnly = enabled }
}

// WithPreviewRows sets the number of rows included in CSVPreview on extracted tables.
func WithPreviewRows(n int) Option {
	return func(c *callConfig) { c.tables.PreviewRows = n }
}

// WithKeepSingleRow retains tables with only one cleaned row in Tables output.
func WithKeepSingleRow(enabled bool) Option {
	return func(c *callConfig) { c.tables.KeepSingleRow = enabled }
}

// WithIncludeHTML includes visible outer HTML on extracted tables or records.
func WithIncludeHTML(enabled bool) Option {
	return func(c *callConfig) {
		c.tables.IncludeHTML = enabled
		c.records.IncludeHTML = enabled
	}
}

// WithMaxRecordGroups sets the maximum number of record groups returned by Records.
func WithMaxRecordGroups(n int) Option {
	return func(c *callConfig) { c.records.MaxGroups = n }
}

// WithPreviewRecords sets the maximum number of sample records returned per group by Records.
func WithPreviewRecords(n int) Option {
	return func(c *callConfig) { c.records.PreviewRecords = n }
}

func plainTextRequest(opts []Option) Request {
	c := applyOptions(opts)
	return Request{Scope: c.scope, Text: &c.text, TableRules: c.rules}
}

func tablesRequest(opts []Option) Request {
	c := applyOptions(opts)
	return Request{Scope: c.scope, Tables: &c.tables, TableRules: c.rules}
}

func recordsRequest(opts []Option) Request {
	c := applyOptions(opts)
	return Request{Scope: c.scope, Records: &c.records, TableRules: TableRules{DivGrids: c.rules.DivGrids, CellTextFallback: c.rules.CellTextFallback}}
}

func sourceMapRequest(opts []Option) Request {
	c := applyOptions(opts)
	return Request{Scope: c.scope, SourceMap: true}
}

var defaultExtractor = New(nil)

// PlainText extracts visible plaintext from HTML using the default Extractor.
// By default it reads the body, converts eligible tables to inline CSV, and omits images.
func PlainText(ctx context.Context, rawHTML []byte, opts ...Option) (string, error) {
	return defaultExtractor.PlainText(ctx, rawHTML, opts...)
}

// Tables extracts cleaned tables from HTML using the default Extractor.
func Tables(ctx context.Context, rawHTML []byte, opts ...Option) ([]Table, error) {
	return defaultExtractor.Tables(ctx, rawHTML, opts...)
}

// Records discovers repeated non-table record groups from HTML using the default Extractor.
func Records(ctx context.Context, rawHTML []byte, opts ...Option) ([]RecordGroup, error) {
	return defaultExtractor.Records(ctx, rawHTML, opts...)
}

// ParseSourceMap extracts unnormalized visible text with byte-offset blocks and
// source node spans from HTML using the default Extractor.
func ParseSourceMap(ctx context.Context, rawHTML []byte, opts ...Option) (*SourceMap, error) {
	return defaultExtractor.SourceMap(ctx, rawHTML, opts...)
}

// PlainText extracts visible plaintext from an already parsed page using the page's limits.
func (p *Page) PlainText(ctx context.Context, opts ...Option) (string, error) {
	res, err := p.Extract(ctx, plainTextRequest(opts))
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// Tables extracts cleaned tables from an already parsed page using the page's limits.
func (p *Page) Tables(ctx context.Context, opts ...Option) ([]Table, error) {
	res, err := p.Extract(ctx, tablesRequest(opts))
	if err != nil {
		return nil, err
	}
	return res.Tables, nil
}

// Records discovers repeated non-table record groups from an already parsed page using the page's limits.
func (p *Page) Records(ctx context.Context, opts ...Option) ([]RecordGroup, error) {
	res, err := p.Extract(ctx, recordsRequest(opts))
	if err != nil {
		return nil, err
	}
	return res.Records, nil
}

// SourceMap extracts a source-mapped text view from an already parsed page using the page's limits.
func (p *Page) SourceMap(ctx context.Context, opts ...Option) (*SourceMap, error) {
	res, err := p.Extract(ctx, sourceMapRequest(opts))
	if err != nil {
		return nil, err
	}
	return res.SourceMap, nil
}

// PlainText parses rawHTML and extracts visible plaintext under e's concurrency,
// timeout, and size limits.
func (e *Extractor) PlainText(ctx context.Context, rawHTML []byte, opts ...Option) (string, error) {
	res, err := e.Extract(ctx, rawHTML, nil, plainTextRequest(opts))
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// Tables parses rawHTML and extracts cleaned tables under e's concurrency,
// timeout, and size limits.
func (e *Extractor) Tables(ctx context.Context, rawHTML []byte, opts ...Option) ([]Table, error) {
	res, err := e.Extract(ctx, rawHTML, nil, tablesRequest(opts))
	if err != nil {
		return nil, err
	}
	return res.Tables, nil
}

// Records parses rawHTML and discovers repeated non-table record groups under e's
// concurrency, timeout, and size limits.
func (e *Extractor) Records(ctx context.Context, rawHTML []byte, opts ...Option) ([]RecordGroup, error) {
	res, err := e.Extract(ctx, rawHTML, nil, recordsRequest(opts))
	if err != nil {
		return nil, err
	}
	return res.Records, nil
}

// SourceMap parses rawHTML and extracts a source-mapped text view under e's
// concurrency, timeout, and size limits.
func (e *Extractor) SourceMap(ctx context.Context, rawHTML []byte, opts ...Option) (*SourceMap, error) {
	res, err := e.Extract(ctx, rawHTML, nil, sourceMapRequest(opts))
	if err != nil {
		return nil, err
	}
	return res.SourceMap, nil
}
