package htmldoc

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

// Normalize each prose line as it arrives. Pending whitespace can be dropped
// at either edge, while generated CSV is appended verbatim at a block boundary.
type proseWriter struct {
	out                                            payload
	pending                                        []byte
	horizontal, lineOpen, afterCSV, boundaryNeeded bool
	lineStart                                      int
}

func (w *proseWriter) lineBreak() {
	w.pending = w.pending[:0]
	w.horizontal = false
	w.lineOpen = false
}
func (w *proseWriter) startLine() error {
	if w.lineOpen {
		return nil
	}
	joined := !w.afterCSV && w.out.b.Len()-w.lineStart <= 3 && bullet(w.out.b.String()[w.lineStart:])
	if w.out.b.Len() > 0 {
		sep := byte('\n')
		if joined {
			sep = ' '
		}
		if err := w.out.WriteByte(sep); err != nil {
			return err
		}
	}
	if !joined {
		w.lineStart = w.out.b.Len()
	}
	w.lineOpen = true
	w.afterCSV = false
	return nil
}
func (w *proseWriter) text(s string) error {
	if s == "" {
		return nil
	}
	if err := w.out.q.ctx.Err(); err != nil {
		return err
	}
	w.boundaryNeeded = needsLF(s)
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			switch b {
			case '\r', '\n':
				w.lineBreak()
				i++
			case ' ', '\t':
				if w.lineOpen && !w.horizontal {
					w.pending = append(w.pending, ' ')
				}
				w.horizontal = true
				i++
			case '\v', '\f':
				if w.lineOpen {
					w.pending = append(w.pending, b)
				}
				w.horizontal = false
				i++
			default:
				if err := w.startLine(); err != nil {
					return err
				}
				if len(w.pending) > 0 {
					if _, err := w.out.Write(w.pending); err != nil {
						return err
					}
					w.pending = w.pending[:0]
				}
				w.horizontal = false
				start := i
				for i++; i < len(s) && s[i] > 32 && s[i] < 127; i++ {
				}
				if _, err := w.out.WriteString(s[start:i]); err != nil {
					return err
				}
			}
			continue
		}
		if err := w.out.q.ctx.Err(); err != nil {
			return err
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case r == '\u2009':
			continue
		case unicode.Is(unicode.Zs, r):
			if w.lineOpen && !w.horizontal {
				w.pending = append(w.pending, ' ')
			}
			w.horizontal = true
		case unicode.IsSpace(r):
			if w.lineOpen {
				w.pending = utf8.AppendRune(w.pending, r)
			}
			w.horizontal = false
		default:
			if err := w.startLine(); err != nil {
				return err
			}
			if len(w.pending) > 0 {
				if _, err := w.out.Write(w.pending); err != nil {
					return err
				}
				w.pending = w.pending[:0]
			}
			w.horizontal = false
			start := i - n
			for i < len(s) && s[i] > 32 && s[i] < 127 {
				i++
			}
			if _, err := w.out.WriteString(s[start:i]); err != nil {
				return err
			}
		}
	}
	return nil
}
func (w *proseWriter) boundary() {
	if w.boundaryNeeded {
		w.lineBreak()
		w.boundaryNeeded = false
	}
}
func (w *proseWriter) csv(s string) error {
	w.lineBreak()
	if w.out.b.Len() > 0 {
		if err := w.out.WriteByte('\n'); err != nil {
			return err
		}
	}
	w.out.b.WriteString(s) // its payload was reserved during table formatting
	w.afterCSV = true
	w.boundaryNeeded = false
	w.lineStart = w.out.b.Len()
	return nil
}
func bullet(s string) bool {
	switch s {
	case "•", "◦", "●", "∙", "·", "⁃", "▪", "▫", "○", "◇", "➢", "※":
		return true
	}
	return false
}

func (q *extraction) plaintext() (string, error) {
	nodes := q.Nodes
	rootID := q.rootID
	if rootID == 0 {
		rootID = q.IDs[q.root]
	}
	w := proseWriter{out: payload{q: q, output: "text"}}
	checkClaims := !q.req.Text.TablesAsProse && len(q.claims) > 0
	var walk func(NodeID, bool, NodeID, bool) error
	walk = func(id NodeID, inCaption bool, parentEnd NodeID, prevStructural bool) error {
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
			if v.SpaceBefore && w.boundaryNeeded {
				if err := w.text(" "); err != nil {
					return err
				}
			}
			return w.text(n.Data)
		}
		if n.Type != html.ElementNode {
			return nil
		}
		if inCaption && n.Data == "table" {
			return nil
		}
		if checkClaims && (n.Data == "table" || q.hasDivGrids && n.Data == "div") {
			if s := q.claims[n]; s != nil && s.converted {
				if s.node != n {
					return nil
				}
				if s.grid == nil {
					for c := id + 1; c < v.End; c = nodes[c].End {
						cv := nodes[c]
						if !cv.Hidden && cv.Node.Type == html.ElementNode && cv.Node.Data == "caption" {
							if err := walk(c, true, v.End, false); err != nil {
								return err
							}
						}
					}
				}
				if err := w.csv(s.block); err != nil {
					return err
				}
				for _, nested := range s.nested {
					if err := walk(nested.id.NodeID, false, nodes[nested.id.NodeID].End, false); err != nil {
						return err
					}
				}
				return nil
			}
		}
		if q.req.Text.ImagesAsMarkdown && n.Data == "img" {
			if src, exists := q.Element(q.ctx, n).Attr("src"); exists {
				// An image renders as its own block.
				w.boundary()
				defer w.boundary()
				for _, part := range []string{"![", tree.Normalize(tree.Attr(n, "alt")), "](", strings.TrimSpace(src)} {
					if err := w.text(part); err != nil {
						return err
					}
				}
				if title := tree.Normalize(tree.Attr(n, "title")); title != "" {
					if err := w.text(" \"" + title + "\""); err != nil {
						return err
					}
				}
				return w.text(")")
			}
		}
		if v.IsStructural {
			w.boundary()
		}
		// Track the last visible non-comment sibling to match omitWhitespace without map lookups.
		childPrevStructural := false
		for c := id + 1; c < v.End; c = nodes[c].End {
			cv := nodes[c]
			if cv.Hidden {
				continue
			}
			if err := walk(c, inCaption, v.End, childPrevStructural); err != nil {
				return err
			}
			if cv.Node.Type != html.CommentNode {
				childPrevStructural = cv.IsStructural
			}
		}
		if v.IsStructural {
			w.boundary()
		}
		return nil
	}
	if err := walk(rootID, false, nodes[rootID].End, false); err != nil {
		return "", err
	}
	return w.out.b.String(), nil
}
