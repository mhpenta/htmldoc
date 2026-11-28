// Package tree owns the recovered HTML tree and its immutable preorder index.
package tree

import (
	"context"
	"iter"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

type ID int
type Info struct {
	Node                        *html.Node
	End                         ID // exclusive subtree end
	Ordinal                     int
	Hidden, HasHidden, HasTable bool
	financialBreak              bool
}
type Tree struct {
	Nodes []Info
	IDs   map[*html.Node]ID
	Body  *html.Node
}

func Index(ctx context.Context, root *html.Node, excluded func(*html.Node) bool) (*Tree, error) {
	return index(ctx, root, excluded, false)
}

func index(ctx context.Context, root *html.Node, excluded func(*html.Node) bool, markedBreaks bool) (*Tree, error) {
	// Large raw-text elements and densely nested tags have very different
	// byte-to-node ratios. Count actual nodes before reserving the index.
	count := 1
	for range root.Descendants() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count++
	}
	t := &Tree{Nodes: make([]Info, 1, count+1), IDs: make(map[*html.Node]ID, count)}
	ordinal := 0
	var visit func(*html.Node, bool) error
	visit = func(n *html.Node, hidden bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := ID(len(t.Nodes))
		t.IDs[n] = id
		financialBreak := false
		if markedBreaks {
			if Is(n, "br") && len(n.Attr) == 1 && n.Attr[0].Key == breakMarker {
				n.Attr = nil
				financialBreak = true
			} else if n.Type == html.TextNode || n.Type == html.CommentNode {
				// The tree builder can consume tokens as text in foreign content.
				n.Data = strings.ReplaceAll(n.Data, markedBreak, closedBreak)
			}
		}
		entry := Info{Node: n, financialBreak: financialBreak, Hidden: hidden || n.Type == html.ElementNode && excluded(n)}
		if Is(n, "table") {
			ordinal++
			entry.Ordinal = ordinal
			entry.HasTable = !entry.Hidden
		}
		if Is(n, "body") && t.Body == nil {
			t.Body = n
		}
		t.Nodes = append(t.Nodes, entry)
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			child := len(t.Nodes)
			if err := visit(c, entry.Hidden); err != nil {
				return err
			}
			v := t.Nodes[child]
			entry.HasHidden = entry.HasHidden || v.Hidden || v.HasHidden
			entry.HasTable = entry.HasTable || v.HasTable
		}
		entry.End = ID(len(t.Nodes))
		t.Nodes[id] = entry
		return nil
	}
	if err := visit(root, false); err != nil {
		return nil, err
	}
	return t, nil
}
func Is(n *html.Node, tag string) bool {
	return n != nil && n.Type == html.ElementNode && n.Data == tag
}
func Attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
func (t *Tree) Info(n *html.Node) Info { return t.Nodes[t.IDs[n]] }
func (t *Tree) Children(n *html.Node) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if !t.Info(c).Hidden && !yield(c) {
				return
			}
		}
	}
}
func (t *Tree) Elements(n *html.Node) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		for c := range t.Children(n) {
			if c.Type == html.ElementNode && !yield(c) {
				return
			}
		}
	}
}
func (t *Tree) Walk(ctx context.Context, root *html.Node, visit func(*html.Node) bool) {
	for i, end := t.IDs[root], t.Info(root).End; i < end && ctx.Err() == nil; {
		v := t.Nodes[i]
		if v.Hidden || !visit(v.Node) {
			i = v.End
		} else {
			i++
		}
	}
}

var Blocks = words("address article aside blockquote caption dd div dl dt figcaption figure footer h1 h2 h3 h4 h5 h6 header hr li main nav ol p pre section table tbody td tfoot th thead tr ul")

func Structural(n *html.Node) bool {
	return n != nil && n.Type == html.ElementNode && (Blocks[n.Data] || n.Data == "br")
}
func words(s string) map[string]bool { return set(strings.Fields(s)) }
func set(s []string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}

type Visibility struct {
	IncludeHidden                                              bool
	ExcludeTags, ExcludeClasses, ExcludeIDs, ExcludeAttributes []string
}

var noncontent = words("script style noscript template head button input select textarea ix:hidden ix:header")

func (v Visibility) Exclusion() func(*html.Node) bool {
	tags, classes, ids, attrs := set(v.ExcludeTags), set(v.ExcludeClasses), set(v.ExcludeIDs), set(v.ExcludeAttributes)
	return func(n *html.Node) bool {
		if noncontent[n.Data] || tags[n.Data] {
			return true
		}
		for _, a := range n.Attr {
			if attrs[a.Key] || a.Key == "id" && ids[a.Val] {
				return true
			}
			if a.Key == "class" && len(classes) > 0 {
				for c := range ClassTokens(a.Val) {
					if classes[c] {
						return true
					}
				}
			}
			if !v.IncludeHidden {
				switch a.Key {
				case "hidden":
					return true
				case "aria-hidden":
					if a.Val == "true" {
						return true
					}
				case "style":
					if hiddenStyle(a.Val) {
						return true
					}
				}
			}
		}
		return false
	}
}
func hiddenStyle(s string) bool {
	for decl := range strings.SplitSeq(strings.ToLower(s), ";") {
		key, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		value, important, has := strings.Cut(value, "!")
		if has && strings.TrimSpace(important) != "important" {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "visibility" && value == "hidden" || key == "display" && value == "none" {
			return true
		}
	}
	return false
}

type TextMode int

const (
	Heuristic TextMode = iota
	Cell
	Label
	FinancialCell
)

// Fragments preserves inline adjacency. Passing a counting sink avoids
// materializing the text of every ancestor when measuring candidate regions.
func (t *Tree) Fragments(ctx context.Context, n *html.Node, mode TextMode, emit func(string)) {
	if ctx.Err() != nil || t.Info(n).Hidden {
		return
	}
	if n.Type == html.TextNode {
		emit(n.Data)
		return
	}
	if n.Type != html.ElementNode {
		return
	}
	if mode == Label && (n.Data == "nav" || n.Data == "svg" || n.Data == "aside") {
		return
	}
	if mode == FinancialCell && n.Data == "br" && !t.Info(n).financialBreak {
		return
	}
	cell := mode == Cell || mode == FinancialCell
	if n.Data == "br" || cell && n.Data == "table" {
		emit(" ")
		return
	}
	block := !cell && Blocks[n.Data]
	if block {
		emit(" ")
	}
	for c := range t.Children(n) {
		t.Fragments(ctx, c, mode, emit)
		if ctx.Err() != nil {
			return
		}
	}
	if block {
		emit(" ")
	}
}
func (t *Tree) Text(ctx context.Context, n *html.Node, mode TextMode) string {
	var b strings.Builder
	t.Fragments(ctx, n, mode, func(s string) { b.WriteString(s) })
	return Normalize(b.String())
}
func Normalize(s string) string { return strings.Join(strings.Fields(s), " ") }
func (t *Tree) TextLen(ctx context.Context, n *html.Node) int {
	size := 0
	space := false
	t.Fragments(ctx, n, Heuristic, func(s string) {
		for _, r := range s {
			if unicode.IsSpace(r) {
				space = size > 0
				continue
			}
			if space {
				size++
				space = false
			}
			size += utf8.RuneLen(r)

		}
	})
	return size
}

// Element is a read-only hook view. Children returns visible element children.
type Element struct {
	t   *Tree
	n   *html.Node
	ctx context.Context
}

func (t *Tree) Element(ctx context.Context, n *html.Node) Element { return Element{t, n, ctx} }
func (e Element) ID() ID                                          { return e.t.IDs[e.n] }
func (e Element) Tag() string                                     { return e.n.Data }
func (e Element) Attr(key string) (string, bool) {
	for _, a := range e.n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// ClassTokens splits a class attribute on the five HTML space characters.
func ClassTokens(s string) iter.Seq[string] {
	return strings.FieldsFuncSeq(s, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' })
}

// HasClass reports whether the element has the exact, case-sensitive HTML class.
func (e Element) HasClass(name string) bool {
	for token := range ClassTokens(Attr(e.n, "class")) {
		if token == name {
			return true
		}
	}
	return false
}
func (e Element) Text() string { return e.t.Text(e.ctx, e.n, Heuristic) }
func (e Element) Children() []Element {
	var out []Element
	for c := range e.t.Elements(e.n) {
		if e.ctx.Err() != nil {
			break
		}
		out = append(out, e.t.Element(e.ctx, c))
	}
	return out
}
