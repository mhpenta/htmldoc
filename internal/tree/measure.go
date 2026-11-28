package tree

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// textMeasure retains the whitespace at fragment edges so inline siblings join
// exactly as they do in Normalize. size counts only the trimmed, normalized text.
type textMeasure struct {
	size              int
	leading, trailing bool
}

func (m *textMeasure) append(next textMeasure) {
	if m.size == 0 {
		m.leading = m.leading || next.leading
	}
	if next.size == 0 {
		m.trailing = m.trailing || next.trailing
		return
	}
	if m.size > 0 && (m.trailing || next.leading) {
		m.size++
	}
	m.size += next.size
	m.trailing = next.trailing
}
func measureText(s string) textMeasure {
	if s == "" {
		return textMeasure{}
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	m := textMeasure{leading: unicode.IsSpace(first), trailing: unicode.IsSpace(last)}
	for word := range strings.FieldsSeq(s) {
		if m.size > 0 {
			m.size++
		}
		m.size += len(word)
	}
	return m
}

// TextLengths measures a visible subtree in one postorder pass. Results are
// indexed relative to the root's preorder ID, including holes for exclusions.
func (t *Tree) TextLengths(ctx context.Context, root *html.Node) ([]int, error) {
	first := t.IDs[root]
	sizes := make([]int, t.Nodes[first].End-first)
	space := textMeasure{leading: true, trailing: true}
	var visit func(*html.Node) textMeasure
	visit = func(n *html.Node) textMeasure {
		if ctx.Err() != nil {
			return textMeasure{}
		}
		var m textMeasure
		switch n.Type {
		case html.TextNode:
			m = measureText(n.Data)
		case html.ElementNode:
			if n.Data == "br" {
				m = space
				break
			}
			block := Blocks[n.Data]
			if block {
				m = space
			}
			for c := range t.Children(n) {
				if ctx.Err() != nil {
					return textMeasure{}
				}
				m.append(visit(c))
			}
			if block {
				m.append(space)
			}
		}
		sizes[t.IDs[n]-first] = m.size
		return m
	}
	if !t.Nodes[first].Hidden {
		visit(root)
	}
	return sizes, ctx.Err()
}
