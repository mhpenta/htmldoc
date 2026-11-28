package htmldoc

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

func (q *extraction) firstChild(n *html.Node, tag string) *html.Node {
	for c := range q.Elements(n) {
		if tree.Is(c, tag) {
			return c
		}
	}
	return nil
}
func (q *extraction) byID(id string) *html.Node {
	if q.ids == nil {
		q.ids = make(map[string]*html.Node)
		q.Walk(q.ctx, q.root, func(n *html.Node) bool {
			if n.Type == html.ElementNode {
				key := tree.Attr(n, "id")
				if key != "" && q.ids[key] == nil {
					q.ids[key] = n
				}
			}
			return true
		})
	}
	return q.ids[id]
}
func (q *extraction) label(s *tableSource, rows [][]string) (string, error) {
	n := s.node
	label := ""
	if f := q.req.Tables.LabelFunc; f != nil {
		label = tree.Normalize(f(q.ctx, q.Element(q.ctx, n), RowsView{rows}))
	}
	if label == "" {
		if c := q.firstChild(n, "caption"); c != nil {
			label = q.Text(q.ctx, c, tree.Label)
		}
	}
	if label == "" {
		label = q.ariaLabel(n)
	}
	if label == "" && s.labelContainer != nil {
		label = q.ariaLabel(s.labelContainer)
	}
	if label == "" && n != q.root && tree.Is(n.Parent, "figure") {
		if c := q.firstChild(n.Parent, "figcaption"); c != nil {
			label = q.Text(q.ctx, c, tree.Label)
		}
	}
	if label == "" {
		label = q.preceding(n)
	}
	if len(label) > 800 {
		start := len(label) - 800
		for !utf8.RuneStart(label[start]) {
			start++
		}
		if start > 0 && label[start-1] != ' ' && label[start] != ' ' {
			if space := strings.IndexByte(label[start:], ' '); space >= 0 {
				start += space + 1
			}
		}
		label = "..." + strings.TrimLeft(label[start:], " ")
	}
	return label, q.charge("table label", len(label))
}
func (q *extraction) ariaLabel(n *html.Node) string {
	var parts []string
	for id := range strings.FieldsSeq(tree.Attr(n, "aria-labelledby")) {
		if c := q.byID(id); c != nil {
			if v := q.Text(q.ctx, c, tree.Label); v != "" {
				parts = append(parts, v)
			}
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	return tree.Normalize(tree.Attr(n, "aria-label"))
}
func (q *extraction) preceding(n *html.Node) string {
	var parts []string
	size := 0
outer:
	for ; n != q.root && n != nil && !tree.Is(n, "body"); n = n.Parent {
		for c := n.PrevSibling; c != nil; c = c.PrevSibling {
			if q.ctx.Err() != nil {
				break outer
			}
			if c.Type != html.ElementNode || q.Info(c).Hidden {
				continue
			}
			if c.Data == "svg" || c.Data == "nav" || c.Data == "aside" {
				continue
			}
			if q.hasTable(c) {
				break outer
			}
			v := q.Text(q.ctx, c, tree.Label)
			if v == "" {
				continue
			}
			if len(parts) > 0 {
				size++
			}
			size += len(v)
			parts = append(parts, v)
			heading := blockKind(c.Data) == BlockHeading
			if !heading {
				count := 0
				for child := range q.Elements(c) {
					count++
					heading = blockKind(child.Data) == BlockHeading
					if count > 1 {
						heading = false
						break
					}
				}
			}
			if heading || size >= 300 || len(v) >= 120 {
				break outer
			}
		}
	}
	slices.Reverse(parts)
	return strings.Join(parts, " ")
}
