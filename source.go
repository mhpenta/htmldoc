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

// NodeID zero denotes a virtual line break or a superscript separator space.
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
		if !IsWhitespace(r) {
			return false
		}
		i += w
	}
	return true
}

func needsLF(s string) bool {
	if s == "" {
		return false
	}
	b := s[len(s)-1]
	if b < utf8.RuneSelf {
		return !(b == ' ' || (b >= '\t' && b <= '\r'))
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return !IsWhitespace(r)
}

func omitWhitespaceID(nodes []tree.Info, id, parentEnd NodeID, prevStructural bool) bool {
	if !isAllWhitespace(nodes[id].Node.Data) {
		return false
	}
	if prevStructural {
		return true
	}
	for next := nodes[id].End; next < parentEnd; next = nodes[next].End {
		v := nodes[next]
		if v.Hidden || v.Node.Type == html.CommentNode {
			continue
		}
		return v.IsStructural
	}
	return false
}

func (q *extraction) sourceMap() (*SourceMap, error) {
	if err := q.ctx.Err(); err != nil {
		return nil, err
	}
	nodes := q.Nodes
	rootID := q.rootID
	if rootID == 0 {
		rootID = q.IDs[q.root]
	}
	d := &SourceMap{Version: ExtractionVersion, Blocks: []Block{}, Spans: []Span{}}
	if nodes[rootID].Hidden {
		return d, nil
	}
	if hint := min(int(nodes[rootID].End-rootID)/4, 1024); hint > 0 {
		d.Blocks = make([]Block, 0, hint)
		d.Spans = make([]Span, 0, hint)
	}
	realSpans := 0
	var b strings.Builder
	needLF := false
	appendSpan := func(s string, id NodeID) error {
		if err := q.charge("source", len(s)); err != nil {
			return err
		}
		start := b.Len()
		d.Spans = append(d.Spans, Span{start, start + len(s), id})
		b.WriteString(s)
		if id != 0 {
			realSpans++
			if s != "" {
				needLF = needsLF(s)
			}
		} else {
			needLF = false
		}
		return nil
	}
	boundary := func() error {
		if needLF {
			return appendSpan("\n", 0)
		}
		return nil
	}
	var walk func(NodeID, int, NodeID, bool) error
	walk = func(id NodeID, parent int, parentEnd NodeID, prevStructural bool) error {
		if err := q.ctx.Err(); err != nil {
			return err
		}
		v := nodes[id]
		if v.Hidden {
			return nil
		}
		n := v.Node
		if n.Type == html.TextNode {
			if omitWhitespaceID(nodes, id, parentEnd, prevStructural) {
				return nil
			}
			if v.SpaceBefore && needLF {
				if err := appendSpan(" ", 0); err != nil {
					return err
				}
			}
			return appendSpan(n.Data, id)
		}
		if n.Type != html.ElementNode {
			return nil
		}
		if v.IsStructural {
			if err := boundary(); err != nil {
				return err
			}
		}
		if v.IsBlock {
			i := len(d.Blocks)
			d.Blocks = append(d.Blocks, Block{i, parent, blockKind(n.Data), b.Len(), b.Len(), id, n.Data})
			parent = i
		}
		// Track the last visible non-comment sibling to match omitWhitespace without map lookups.
		childPrevStructural := false
		for c := id + 1; c < v.End; c = nodes[c].End {
			cv := nodes[c]
			if cv.Hidden {
				continue
			}
			if err := walk(c, parent, v.End, childPrevStructural); err != nil {
				return err
			}
			if cv.Node.Type != html.CommentNode {
				childPrevStructural = cv.IsStructural
			}
		}
		if v.IsBlock {
			d.Blocks[parent].End = b.Len()
		}
		if v.IsStructural {
			return boundary()
		}
		return nil
	}
	if err := walk(rootID, -1, nodes[rootID].End, false); err != nil {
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
