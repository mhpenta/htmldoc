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
	IsBlock, IsStructural       bool
	SpaceBefore                 bool // Virtual word boundary next to a numeric superscript.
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Large raw-text elements and densely nested tags have very different
	// byte-to-node ratios. Count actual nodes before reserving the index.
	count := 0
	var countNodes func(*html.Node) error
	countNodes = func(n *html.Node) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		count++
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := countNodes(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := countNodes(root); err != nil {
		return nil, err
	}
	t := &Tree{Nodes: make([]Info, 1, count+1), IDs: make(map[*html.Node]ID, count)}
	ordinal := 0
	var prev inlineText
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
			} else if (n.Type == html.TextNode || n.Type == html.CommentNode) && strings.IndexByte(n.Data, breakMarker[0]) >= 0 {
				// The tree builder can consume tokens as text in foreign content.
				n.Data = strings.ReplaceAll(n.Data, markedBreak, closedBreak)
			}
		}
		var isBlock, isStructural bool
		isHidden := hidden
		if n.Type == html.ElementNode {
			isBlock = isBlockTag(n.Data)
			isStructural = isBlock || n.Data == "br"
			if !isHidden {
				isHidden = excluded(n)
			}
		}
		entry := Info{
			Node:           n,
			Hidden:         isHidden,
			IsBlock:        isBlock,
			IsStructural:   isStructural,
			financialBreak: financialBreak,
		}
		if !isHidden {
			if isStructural {
				prev = inlineText{}
			} else if n.Type == html.TextNode && n.Data != "" {
				entry.SpaceBefore = prev.spaceBefore(n)
			}
		}
		if n.Type == html.ElementNode {
			if n.Data == "table" {
				ordinal++
				entry.Ordinal = ordinal
				entry.HasTable = !entry.Hidden
			} else if n.Data == "body" && t.Body == nil {
				t.Body = n
			}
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
		if isStructural && !isHidden {
			prev = inlineText{}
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

// Children yields visible direct children using the preorder End links:
// direct children of node id occupy [id+1, Nodes[id].End), stepping by Nodes[c].End.
func (t *Tree) Children(n *html.Node) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		id := t.IDs[n]
		nodes := t.Nodes
		end := nodes[id].End
		for c := id + 1; c < end; c = nodes[c].End {
			if !nodes[c].Hidden && !yield(nodes[c].Node) {
				return
			}
		}
	}
}
func (t *Tree) Elements(n *html.Node) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		id := t.IDs[n]
		nodes := t.Nodes
		end := nodes[id].End
		for c := id + 1; c < end; c = nodes[c].End {
			v := nodes[c]
			if !v.Hidden && v.Node.Type == html.ElementNode && !yield(v.Node) {
				return
			}
		}
	}
}
func (t *Tree) Walk(ctx context.Context, root *html.Node, visit func(*html.Node) bool) {
	id := t.IDs[root]
	nodes := t.Nodes
	for i, end := id, nodes[id].End; i < end && ctx.Err() == nil; {
		v := nodes[i]
		if v.Hidden || !visit(v.Node) {
			i = v.End
		} else {
			i++
		}
	}
}

var Blocks = words("address article aside blockquote caption dd div dl dt figcaption figure footer h1 h2 h3 h4 h5 h6 header hr li main nav ol p pre section table tbody td tfoot th thead tr ul")

func isBlockTag(tag string) bool {
	switch tag {
	case "address", "article", "aside", "blockquote", "caption",
		"dd", "div", "dl", "dt", "figcaption", "figure", "footer",
		"h1", "h2", "h3", "h4", "h5", "h6", "header", "hr",
		"li", "main", "nav", "ol", "p", "pre", "section",
		"table", "tbody", "td", "tfoot", "th", "thead", "tr", "ul":
		return true
	}
	return false
}

func isNoncontentTag(tag string) bool {
	switch tag {
	case "script", "style", "noscript", "template", "head",
		"button", "input", "select", "textarea", "ix:hidden", "ix:header":
		return true
	}
	return false
}

func Structural(n *html.Node) bool {
	return n != nil && n.Type == html.ElementNode && (isBlockTag(n.Data) || n.Data == "br")
}
func words(s string) map[string]bool { return set(strings.Fields(s)) }
func set(s []string) map[string]bool {
	if len(s) == 0 {
		return nil
	}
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

func (v Visibility) Exclusion() func(*html.Node) bool {
	tags, classes, ids, attrs := set(v.ExcludeTags), set(v.ExcludeClasses), set(v.ExcludeIDs), set(v.ExcludeAttributes)
	return func(n *html.Node) bool {
		if isNoncontentTag(n.Data) || len(tags) > 0 && tags[n.Data] {
			return true
		}
		for _, a := range n.Attr {
			if len(attrs) > 0 && attrs[a.Key] || len(ids) > 0 && a.Key == "id" && ids[a.Val] {
				return true
			}
			if len(classes) > 0 && a.Key == "class" {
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

func isASCIISpace(b byte) bool {
	return b == ' ' || (b >= '\t' && b <= '\r')
}

func trimSpace(s string) string {
	start := 0
	for start < len(s) && isASCIISpace(s[start]) {
		start++
	}
	end := len(s)
	for end > start && isASCIISpace(s[end-1]) {
		end--
	}
	s = s[start:end]
	if len(s) > 0 && (s[0] >= utf8.RuneSelf || s[len(s)-1] >= utf8.RuneSelf) {
		return strings.TrimSpace(s)
	}
	return s
}

// asciiEqualLower reports whether strings.ToLower(s) == lower for an ASCII
// lowercase target containing no 'k' (the only ASCII letter with a non-ASCII
// Unicode ToLower mapping, U+212A).
func asciiEqualLower(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i]|0x20 != lower[i] {
			return false
		}
	}
	return true
}

func hiddenStyle(s string) bool {
	for s != "" {
		var decl string
		if i := strings.IndexByte(s, ';'); i >= 0 {
			decl, s = s[:i], s[i+1:]
		} else {
			decl, s = s, ""
		}
		colon := strings.IndexByte(decl, ':')
		if colon < 0 {
			continue
		}
		key := trimSpace(decl[:colon])
		var wantVal string
		if len(key) == 7 && asciiEqualLower(key, "display") {
			wantVal = "none"
		} else if len(key) == 10 && asciiEqualLower(key, "visibility") {
			wantVal = "hidden"
		} else {
			continue
		}
		value := decl[colon+1:]
		if bang := strings.IndexByte(value, '!'); bang >= 0 {
			important := trimSpace(value[bang+1:])
			if !asciiEqualLower(important, "important") {
				continue
			}
			value = value[:bang]
		}
		if asciiEqualLower(trimSpace(value), wantVal) {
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
	t.fragmentsID(ctx, t.IDs[n], mode, emit)
}

func (t *Tree) fragmentsID(ctx context.Context, id ID, mode TextMode, emit func(string)) {
	if ctx.Err() != nil {
		return
	}
	nodes := t.Nodes
	v := nodes[id]
	if v.Hidden {
		return
	}
	n := v.Node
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
	if mode == FinancialCell && n.Data == "br" && !v.financialBreak {
		return
	}
	cell := mode == Cell || mode == FinancialCell
	if n.Data == "br" || cell && n.Data == "table" {
		emit(" ")
		return
	}
	block := !cell && v.IsBlock
	if block {
		emit(" ")
	}
	end := v.End
	for c := id + 1; c < end; c = nodes[c].End {
		if !nodes[c].Hidden {
			t.fragmentsID(ctx, c, mode, emit)
			if ctx.Err() != nil {
				return
			}
		}
	}
	if block {
		emit(" ")
	}
}

func appendNormalized(dst []byte, s string, pendingSpace bool) ([]byte, bool) {
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if isASCIISpace(b) {
				pendingSpace = pendingSpace || len(dst) > 0
				i++
				continue
			}
			if pendingSpace {
				dst = append(dst, ' ')
				pendingSpace = false
			}
			start := i
			for i++; i < len(s) && s[i] > ' ' && s[i] < utf8.RuneSelf; i++ {
			}
			dst = append(dst, s[start:i]...)
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			pendingSpace = pendingSpace || len(dst) > 0
		} else {
			if pendingSpace {
				dst = append(dst, ' ')
				pendingSpace = false
			}
			dst = append(dst, s[i:i+w]...)
		}
		i += w
	}
	return dst, pendingSpace
}

// cleanASCIISingle checks if s's trimmed interior is already normalized ASCII
// so it can be returned as a zero-allocation subslice.
func cleanASCIISingle(s string) (trimmed string, trailSpace, fast bool) {
	if s == "" || s == "\u00a0" {
		return "", s != "", true
	}
	start := 0
	for start < len(s) && isASCIISpace(s[start]) {
		start++
	}
	if start == len(s) {
		return "", true, true
	}
	end := len(s)
	for end > start && isASCIISpace(s[end-1]) {
		end--
	}
	if len(s)-(end-start) > 64 {
		return "", false, false
	}
	prevSpace := false
	for i := start; i < end; i++ {
		b := s[i]
		if b >= utf8.RuneSelf || (b >= '\t' && b <= '\r') || (b == ' ' && prevSpace) {
			return "", false, false
		}
		prevSpace = b == ' '
	}
	return s[start:end], end < len(s), true
}

func (t *Tree) Text(ctx context.Context, n *html.Node, mode TextMode) string {
	return t.TextIDBuf(ctx, t.IDs[n], mode, nil)
}

// TextIDBuf extracts normalized text for node id, reusing scratch storage in buf when non-nil.
func (t *Tree) TextIDBuf(ctx context.Context, id ID, mode TextMode, buf *[]byte) string {
	var dst []byte
	if buf != nil {
		dst = (*buf)[:0]
	}
	var single string
	hasSingle, pendingSpace := false, false
	t.fragmentsID(ctx, id, mode, func(s string) {
		if s == "" {
			return
		}
		if !hasSingle && len(dst) == 0 {
			if trimmed, trail, fast := cleanASCIISingle(s); fast {
				if trimmed != "" {
					single, hasSingle, pendingSpace = trimmed, true, trail
				}
				return
			}
			dst, pendingSpace = appendNormalized(dst, s, false)
			return
		}
		if hasSingle {
			dst = append(dst, single...)
			hasSingle = false
		}
		dst, pendingSpace = appendNormalized(dst, s, pendingSpace)
	})
	if buf != nil {
		*buf = dst
	}
	if hasSingle {
		return single
	}
	if len(dst) == 0 {
		return ""
	}
	return string(dst)
}

func Normalize(s string) string {
	if trimmed, _, fast := cleanASCIISingle(s); fast {
		return trimmed
	}
	dst, _ := appendNormalized(make([]byte, 0, len(s)), s, false)
	if len(dst) == 0 {
		return ""
	}
	return string(dst)
}

func (t *Tree) TextLen(ctx context.Context, n *html.Node) int {
	return t.TextLenID(ctx, t.IDs[n])
}

func (t *Tree) TextLenID(ctx context.Context, id ID) int {
	size := 0
	space := false
	t.fragmentsID(ctx, id, Heuristic, func(s string) {
		for i := 0; i < len(s); {
			b := s[i]
			if b < utf8.RuneSelf {
				if isASCIISpace(b) {
					space = size > 0
					i++
					continue
				}
				if space {
					size++
					space = false
				}
				start := i
				for i++; i < len(s) && s[i] > ' ' && s[i] < utf8.RuneSelf; i++ {
				}
				size += i - start
				continue
			}
			r, w := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				space = size > 0
			} else {
				if space {
					size++
					space = false
				}
				size += w
			}
			i += w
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
