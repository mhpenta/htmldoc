package htmldoc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

// Page holds parsed HTML and can be reused concurrently. Each extraction has its own limits.
type Page struct {
	dom    *tree.Tree
	limits Limits
	meta   Metadata
}

// Parse accepts nonblank UTF-8 HTML and records recovery in result metadata.
// Pass nil for opts to use default visibility exclusions and limits.
func Parse(ctx context.Context, raw []byte, opts *ParseOptions) (*Page, error) {
	var cfg ParseOptions
	if opts != nil {
		cfg = *opts
	}
	if !cfg.Limits.valid() {
		return nil, ErrInvalidOptions
	}
	limits := cfg.Limits.defaults()
	if int64(len(raw)) > limits.MaxInputBytes {
		return nil, ErrHTMLTooLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, ErrInvalidUTF8
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrEmptyHTML
	}
	excluded := cfg.Visibility.Exclusion()
	dom, rec, err := tree.Parse(ctx, raw, limits.MaxInputBytes, excluded)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrParse, err)
	}
	return &Page{dom, limits, Metadata{ExtractionVersion: ExtractionVersion, InputBytes: len(raw), Name: cfg.Name, Recovery: rec}}, nil
}

// Extract reads the requested text, tables, records, or source map from the page
// in a single pass, sharing table work across outputs.
// If any requested output fails, Extract returns a zero Result and the error.
func (p *Page) Extract(ctx context.Context, req Request) (Result, error) {
	sel, err := req.validate()
	if err != nil {
		return Result{}, err
	}
	return p.extract(ctx, req, sel)
}

func isMainPattern(n *html.Node) bool {
	if n.Data == "section" {
		for _, a := range n.Attr {
			if a.Key == "class" {
				for tok := range tree.ClassTokens(a.Val) {
					if tok == "content" {
						return true
					}
				}
			}
		}
		return false
	}
	if n.Data != "div" {
		return false
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "id":
			switch a.Val {
			case "content", "main-content", "main":
				return true
			}
		case "class":
			for tok := range tree.ClassTokens(a.Val) {
				switch tok {
				case "content", "main-content", "article", "post", "entry-content", "post-content":
					return true
				}
			}
		}
	}
	return false
}

func hasChromeKeyword(s string) bool {
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	return strings.Contains(lower, "nav") || strings.Contains(lower, "header") || strings.Contains(lower, "footer") || strings.Contains(lower, "sidebar") || strings.Contains(lower, "menu")
}

func (p *Page) resolve(ctx context.Context, s Scope, sel cascadia.Selector) (*html.Node, error) {
	t := p.dom
	nodes := t.Nodes
	body := t.Body
	if sel != nil {
		for _, v := range nodes[1:] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if v.Node.Type == html.ElementNode && sel.Match(v.Node) {
				return v.Node, nil
			}
		}
		return nil, fmt.Errorf("%w: %q", ErrScopeNotFound, s.css)
	}
	if body == nil {
		return nil, ErrScopeNotFound
	}
	if s.mode != "main" {
		return body, nil
	}
	bodyID := t.IDs[body]
	bodyEnd := nodes[bodyID].End
	var explicit [3]*html.Node
	for i := bodyID; i < bodyEnd; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v := nodes[i]
		n := v.Node
		if v.Hidden || n.Type != html.ElementNode {
			i = v.End
			continue
		}
		if n.Data == "main" {
			return n, nil
		}
		if n.Data == "article" && explicit[1] == nil {
			explicit[1] = n
		}
		if explicit[2] == nil && tree.Attr(n, "role") == "main" {
			explicit[2] = n
		}
		i++
	}
	for _, n := range explicit {
		if n != nil {
			return n, nil
		}
	}
	bestID, best, size := bodyID, body, 0
	consider := func(id NodeID, n *html.Node) {
		if v := t.TextLenID(ctx, id); v > size || v == size && v > 0 && id < bestID {
			bestID, best, size = id, n, v
		}
	}
	for i := bodyID; i < bodyEnd; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v := nodes[i]
		if v.Hidden {
			i = v.End
			continue
		}
		n := v.Node
		if n.Type == html.ElementNode && isMainPattern(n) {
			consider(i, n)
		}
		i++
	}
	if size < 500 {
		for c := bodyID + 1; c < bodyEnd; c = nodes[c].End {
			v := nodes[c]
			if v.Hidden {
				continue
			}
			n := v.Node
			if n.Type != html.ElementNode || n.Data != "div" && n.Data != "section" {
				continue
			}
			if !hasChromeKeyword(tree.Attr(n, "class")) && !hasChromeKeyword(tree.Attr(n, "id")) {
				consider(c, n)
			}
		}
	}
	return best, ctx.Err()
}

// An extraction owns every mutable plan, counter, and output buffer for one call.
type extraction struct {
	*tree.Tree
	ctx              context.Context
	req              Request
	root             *html.Node
	rootID           NodeID
	limits           Limits
	expanded, output int64
	sources          []*tableSource
	claims           map[*html.Node]*tableSource
	containsClaim    map[*html.Node]bool
	hasDivGrids      bool
	ids              map[string]*html.Node
	textBuf          []byte
	expandBuf        *expandScratch
	stats            workCounts
}
type workCounts struct{ expansions, fullCSV, outerHTML int }

func (p *Page) extract(ctx context.Context, r Request, sel cascadia.Selector) (Result, error) {
	if p == nil || p.dom == nil {
		return Result{}, ErrInvalidOptions
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	n, err := p.resolve(ctx, r.Scope, sel)
	if err != nil {
		return Result{}, err
	}
	rootID := p.dom.IDs[n]
	q := extraction{Tree: p.dom, ctx: ctx, req: r, root: n, rootID: rootID, limits: p.limits}
	meta := p.meta
	meta.Scope = r.Scope
	meta.ScopeNodeID = rootID
	return q.run(meta)
}

func (q *extraction) run(meta Metadata) (Result, error) {
	r := Result{Meta: meta}
	if q.req.Tables != nil {
		r.Tables = []Table{}
	}
	if q.req.Records != nil {
		r.Records = []RecordGroup{}
	}
	var err error
	inline := q.req.Text != nil && !q.req.Text.TablesAsProse
	if q.req.Tables != nil || inline || q.req.Records != nil && q.req.TableRules.DivGrids {
		if err = q.plan(); err != nil {
			return Result{}, err
		}
		if inline || q.req.Tables != nil {
			if r.Tables, err = q.buildTables(); err != nil {
				return Result{}, err
			}
		}
	}
	if q.req.SourceMap {
		if r.SourceMap, err = q.sourceMap(); err != nil {
			return Result{}, err
		}
	}
	if q.req.Text != nil {
		v, err := q.plaintext()
		if err != nil {
			return Result{}, err
		}
		r.Text = v
	}
	if q.req.Records != nil {
		if r.Records, err = q.records(); err != nil {
			return Result{}, err
		}
	}
	if err = q.ctx.Err(); err != nil {
		return Result{}, err
	}
	return r, nil
}

func (q *extraction) charge(output string, n int) error {
	if err := q.ctx.Err(); err != nil {
		return err
	}
	if int64(n) > q.limits.MaxOutputBytes-q.output {
		return &OutputLimitError{output, q.limits.MaxOutputBytes}
	}
	q.output += int64(n)
	return nil
}

// payload charges the representation as it is written, before growing it.
type payload struct {
	q      *extraction
	output string
	b      strings.Builder
}

func (p *payload) WriteString(s string) (int, error) {
	if err := p.q.charge(p.output, len(s)); err != nil {
		return 0, err
	}
	return p.b.WriteString(s)
}
func (p *payload) Write(b []byte) (int, error) {
	if err := p.q.charge(p.output, len(b)); err != nil {
		return 0, err
	}
	return p.b.Write(b)
}
func (p *payload) WriteByte(v byte) error {
	if err := p.q.charge(p.output, 1); err != nil {
		return err
	}
	return p.b.WriteByte(v)
}

func (q *extraction) visibleHTML(w io.Writer, n *html.Node) error {
	if err := q.ctx.Err(); err != nil {
		return err
	}
	root, err := q.renderNode(n, n.NextSibling)
	if err != nil {
		return err
	}
	return html.Render(w, root)
}

// Render follows FirstChild and NextSibling. Share original branches wherever
// those links still fit, retaining the original ancestry for namespace checks.
// This view belongs to one render and never changes the indexed page.
func (q *extraction) renderNode(n, next *html.Node) (*html.Node, error) {
	first := n.FirstChild
	if q.Info(n).HasHidden {
		first = nil
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			if err := q.ctx.Err(); err != nil {
				return nil, err
			}
			if q.Info(c).Hidden {
				continue
			}
			var err error
			first, err = q.renderNode(c, first)
			if err != nil {
				return nil, err
			}
		}
	}
	if first == n.FirstChild && next == n.NextSibling {
		return n, nil
	}
	cp := *n
	cp.FirstChild, cp.NextSibling = first, next
	return &cp, nil
}
