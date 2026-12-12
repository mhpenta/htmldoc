package tree

import (
	"context"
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
	var m textMeasure
	i := 0
	for i < len(s) {
		b := s[i]
		if b < utf8.RuneSelf {
			if isASCIISpace(b) {
				if i == 0 {
					m.leading = true
				}
				m.trailing = true
				i++
				continue
			}
			if m.size > 0 && m.trailing {
				m.size++
			}
			m.trailing = false
			start := i
			i++
			for i < len(s) && s[i] > ' ' && s[i] < utf8.RuneSelf {
				i++
			}
			m.size += i - start
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			if i == 0 {
				m.leading = true
			}
			m.trailing = true
			i += w
			continue
		}
		if m.size > 0 && m.trailing {
			m.size++
		}
		m.trailing = false
		m.size += w
		i += w
	}
	return m
}

// TextLengths measures a visible subtree in one postorder pass. Results are
// indexed relative to the root's preorder ID, including holes for exclusions.
func (t *Tree) TextLengths(ctx context.Context, root *html.Node) ([]int, error) {
	return t.TextLengthsID(ctx, t.IDs[root])
}

func (t *Tree) TextLengthsID(ctx context.Context, first ID) ([]int, error) {
	nodes := t.Nodes
	sizes := make([]int, nodes[first].End-first)
	space := textMeasure{leading: true, trailing: true}
	var visit func(ID) textMeasure
	visit = func(id ID) textMeasure {
		if ctx.Err() != nil {
			return textMeasure{}
		}
		v := nodes[id]
		n := v.Node
		var m textMeasure
		switch n.Type {
		case html.TextNode:
			m = measureText(n.Data)
		case html.ElementNode:
			if n.Data == "br" {
				m = space
				break
			}
			block := v.IsBlock
			if block {
				m = space
			}
			end := v.End
			for c := id + 1; c < end; c = nodes[c].End {
				if !nodes[c].Hidden {
					m.append(visit(c))
					if ctx.Err() != nil {
						return textMeasure{}
					}
				}
			}
			if block {
				m.append(space)
			}
		}
		sizes[id-first] = m.size
		return m
	}
	if !nodes[first].Hidden {
		visit(first)
	}
	return sizes, ctx.Err()
}
