package tree

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Numeric filing references often use a raised font or a span inside a link.
// Only inspect short digit runs. Ordinary inline markup can split a single
// word, number or identifier across several text nodes.
func numericSuperscript(n *html.Node) bool {
	s := strings.TrimSpace(n.Data)
	if len(s) == 0 || len(s) > 3 {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	for p := n.Parent; p != nil && !Structural(p); p = p.Parent {
		if p.Data == "sup" || raisedStyle(Attr(p, "style")) {
			return true
		}
	}
	return false
}

func raisedStyle(style string) bool {
	var relative, raised, super bool
	for decl := range strings.SplitSeq(style, ";") {
		key, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		if v, suffix, found := strings.Cut(value, "!"); found {
			if !strings.EqualFold(strings.TrimSpace(suffix), "important") {
				continue
			}
			value = v
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case strings.EqualFold(key, "vertical-align"):
			super = strings.EqualFold(value, "super")
		case strings.EqualFold(key, "position"):
			relative = strings.EqualFold(value, "relative")
		case strings.EqualFold(key, "top"):
			raised = strings.HasPrefix(value, "-") && strings.ContainsAny(value, "123456789")
		}
	}
	return super || relative && raised
}

// Track adjacent visible text across inline wrappers. Structural breaks
// already separate words. A virtual space never changes an HTML text node.
type inlineText struct {
	last        string
	superscript bool
}

func (prev *inlineText) spaceBefore(n *html.Node) bool {
	marker := numericSuperscript(n)
	space := false
	if marker || prev.superscript {
		left, _ := utf8.DecodeLastRuneInString(prev.last)
		right, _ := utf8.DecodeRuneInString(n.Data)
		space = (unicode.IsLetter(left) || unicode.IsNumber(left)) &&
			(unicode.IsLetter(right) || unicode.IsNumber(right))
	}
	prev.last, prev.superscript = n.Data, marker
	return space
}
