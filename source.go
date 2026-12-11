package htmldoc

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

type BlockKind string

const (
	BlockParagraph BlockKind = "paragraph"
	BlockHeading   BlockKind = "heading"
	BlockListItem  BlockKind = "list_item"
	BlockTable     BlockKind = "table"
	BlockTableCell BlockKind = "table_cell"
	BlockContainer BlockKind = "container"
)

func blockKind(tag string) BlockKind {
	switch tag {
	case "p":
		return BlockParagraph
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return BlockHeading
	case "li":
		return BlockListItem
	case "table":
		return BlockTable
	case "td", "th":
		return BlockTableCell
	default:
		return BlockContainer
	}
}

type Block struct {
	Index, Parent int
	Kind          BlockKind
	Start, End    int
	NodeID        NodeID
	Tag           string // HTML element name, including "tr" for filing chunk boundaries.
}

// NodeID zero denotes a virtual LF.
type Span struct {
	Start, End int
	NodeID     NodeID
}
type NodeRange struct {
	NodeID     NodeID
	Start, End int
}

// SourceMap holds unnormalized visible text with byte-offset block ranges and
// source text-node spans for mapping citations back into the parsed HTML.
type SourceMap struct {
	Text    string
	Blocks  []Block
	Spans   []Span
	Version int
	nodes   []sourceNode // Immutable lookup, independent of caller-owned Text and Spans.
}

type sourceNode struct {
	id    NodeID
	value string
}

func (m *SourceMap) NodeText(id NodeID) (string, bool) {
	if m == nil {
		return "", false
	}
	i := sort.Search(len(m.nodes), func(i int) bool { return m.nodes[i].id >= id })
	if i == len(m.nodes) || m.nodes[i].id != id {
		return "", false
	}
	return m.nodes[i].value, true
}
func (m *SourceMap) NodeRanges(start, end int) ([]NodeRange, error) {
	if m == nil || start < 0 || end <= start || end > len(m.Text) || !utf8.RuneStart(m.Text[start]) || end < len(m.Text) && !utf8.RuneStart(m.Text[end]) {
		return nil, ErrInvalidRange
	}
	var out []NodeRange
	i := sort.Search(len(m.Spans), func(i int) bool { return m.Spans[i].End > start })
	for _, s := range m.Spans[i:] {
		if s.Start >= end {
			break
		}
		if s.NodeID != 0 {
			out = append(out, NodeRange{s.NodeID, max(start, s.Start) - s.Start, min(end, s.End) - s.Start})
		}
	}
	return out, nil
}

// IsWhitespace reports whether r is an ECMAScript whitespace character so
// server and browser text extraction agree even where Go's unicode.IsSpace
// differs (for example, U+0085 NEL is not ECMAScript whitespace, whereas
// U+FEFF BOM is).
func IsWhitespace(r rune) bool {
	return r >= '\t' && r <= '\r' || r == ' ' || r == 0xa0 || r == 0x1680 || r >= 0x2000 && r <= 0x200a || r == 0x2028 || r == 0x2029 || r == 0x202f || r == 0x205f || r == 0x3000 || r == 0xfeff
}
func needsLF(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return !IsWhitespace(r)
}
func (q *extraction) omitWhitespace(n *html.Node) bool {
	if strings.TrimFunc(n.Data, IsWhitespace) != "" {
		return false
	}
	prev, next := n.PrevSibling, n.NextSibling
	for prev != nil && (q.Info(prev).Hidden || prev.Type == html.CommentNode) {
		prev = prev.PrevSibling
	}
	for next != nil && (q.Info(next).Hidden || next.Type == html.CommentNode) {
		next = next.NextSibling
	}
	return tree.Structural(prev) || tree.Structural(next)
}

func (q *extraction) sourceMap() (*SourceMap, error) {
	d := &SourceMap{Version: ExtractionVersion, Blocks: []Block{}, Spans: []Span{}}
	realSpans := 0
	var b strings.Builder
	appendSpan := func(s string, id NodeID) error {
		if err := q.charge("source", len(s)); err != nil {
			return err
		}
		d.Spans = append(d.Spans, Span{b.Len(), b.Len() + len(s), id})
		b.WriteString(s)
		if id != 0 {
			realSpans++
		}
		return nil
	}
	boundary := func() error {
		if needsLF(b.String()) {
			return appendSpan("\n", 0)
		}
		return nil
	}
	var walk func(*html.Node, int) error
	walk = func(n *html.Node, parent int) error {
		if err := q.ctx.Err(); err != nil {
			return err
		}
		if q.Info(n).Hidden {
			return nil
		}
		if n.Type == html.TextNode {
			if q.omitWhitespace(n) {
				return nil
			}
			return appendSpan(n.Data, q.IDs[n])
		}
		if n.Type != html.ElementNode {
			return nil
		}
		structural := tree.Structural(n)
		if structural {
			if err := boundary(); err != nil {
				return err
			}
		}
		block := tree.Blocks[n.Data]
		if block {
			i := len(d.Blocks)
			d.Blocks = append(d.Blocks, Block{i, parent, blockKind(n.Data), b.Len(), b.Len(), q.IDs[n], n.Data})
			parent = i
		}
		for c := range q.Children(n) {
			if err := walk(c, parent); err != nil {
				return err
			}
		}
		if block {
			d.Blocks[parent].End = b.Len()
		}
		if structural {
			return boundary()
		}
		return nil
	}
	if err := walk(q.root, -1); err != nil {
		return nil, err
	}
	d.Text = b.String()
	d.nodes = make([]sourceNode, 0, realSpans)
	for _, s := range d.Spans {
		if err := q.ctx.Err(); err != nil {
			return nil, err
		}
		if s.NodeID != 0 {
			d.nodes = append(d.nodes, sourceNode{s.NodeID, d.Text[s.Start:s.End]})
		}
	}
	return d, nil
}
