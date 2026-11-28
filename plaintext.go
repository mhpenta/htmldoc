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
	pending                                        strings.Builder
	horizontal, lineOpen, afterCSV, boundaryNeeded bool
	lineStart                                      int
}

func (w *proseWriter) lineBreak() {
	w.pending.Reset()
	w.horizontal = false
	w.lineOpen = false
}
func (w *proseWriter) startLine() error {
	if w.lineOpen {
		return nil
	}
	joined := !w.afterCSV && bullet(w.out.b.String()[w.lineStart:])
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
	if s != "" {
		w.boundaryNeeded = needsLF(s)
	}
	for i := 0; i < len(s); {
		if err := w.out.q.ctx.Err(); err != nil {
			return err
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case r == '\r' || r == '\n':
			w.lineBreak()
		case r == '\u2009':
			continue
		case r == '\t' || unicode.Is(unicode.Zs, r):
			if w.lineOpen && !w.horizontal {
				w.pending.WriteByte(' ')
			}
			w.horizontal = true
		case unicode.IsSpace(r):
			if w.lineOpen {
				w.pending.WriteRune(r)
			}
			w.horizontal = false
		default:
			if err := w.startLine(); err != nil {
				return err
			}
			if w.pending.Len() > 0 {
				if _, err := w.out.WriteString(w.pending.String()); err != nil {
					return err
				}
				w.pending.Reset()
			}
			w.horizontal = false
			// Most prose consists of contiguous ASCII words.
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
	w := proseWriter{out: payload{q: q, output: "text"}}
	var walk func(*html.Node, bool) error
	walk = func(n *html.Node, inCaption bool) error {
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
			return w.text(n.Data)
		}
		if n.Type != html.ElementNode {
			return nil
		}
		if inCaption && tree.Is(n, "table") {
			return nil
		}
		if !q.req.Text.TablesAsProse {
			if s := q.claims[n]; s != nil && s.converted {
				if s.node != n {
					return nil
				}
				if s.grid == nil {
					for c := range q.Elements(n) {
						if tree.Is(c, "caption") {
							if err := walk(c, true); err != nil {
								return err
							}
						}
					}
				}
				if err := w.csv(s.block); err != nil {
					return err
				}
				for _, nested := range s.nested {
					if err := walk(nested.node, false); err != nil {
						return err
					}
				}
				return nil
			}
		}
		if tree.Is(n, "img") && q.req.Text.ImagesAsMarkdown {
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
		if tree.Structural(n) {
			w.boundary()
		}
		for c := range q.Children(n) {
			if err := walk(c, inCaption); err != nil {
				return err
			}
		}
		if tree.Structural(n) {
			w.boundary()
		}
		return nil
	}
	if err := walk(q.root, false); err != nil {
		return "", err
	}
	return w.out.b.String(), nil
}
