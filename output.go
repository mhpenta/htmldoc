package htmldoc

import (
	"io"
	"strings"

	"github.com/mhpenta/htmldoc/csvutil"
	"golang.org/x/net/html"
)

// payload charges the representation as it is written, before growing it.
type payload struct {
	q      *extraction
	output string
	b      strings.Builder
}

func (p *payload) WriteString(s string) (int, error) {
	if err := p.q.charge(p.output, len(s)); err != nil {
		return 0, err
	}
	return p.b.WriteString(s)
}
func (p *payload) Write(b []byte) (int, error) {
	if err := p.q.charge(p.output, len(b)); err != nil {
		return 0, err
	}
	return p.b.Write(b)
}
func (p *payload) WriteByte(v byte) error {
	if err := p.q.charge(p.output, 1); err != nil {
		return err
	}
	return p.b.WriteByte(v)
}

// Encode once, retaining the prefix at a record boundary when a preview was
// requested. Each requested string is charged even when it shares backing bytes.
func (q *extraction) encode(s *tableSource, rows [][]string, t *Table, full, inline bool, preview int) error {
	output := "table preview"
	if full {
		output = "tables"
	} else if inline {
		output = "text"
	}
	w := payload{q: q, output: output}
	delim := q.req.TableRules.Delimiter
	if preview > 0 {
		more := (full || inline) && preview < len(rows)
		if err := csvutil.Write(&w, rows[:preview], delim, false, full || more); err != nil {
			return err
		}
		t.CSVPreview = strings.TrimSuffix(w.b.String(), "\n")
		if !inline && !full {
			return nil
		}
		if err := q.charge("table preview", len(t.CSVPreview)); err != nil {
			return err
		}
	}
	if err := csvutil.Write(&w, rows[preview:], delim, false, full); err != nil {
		return err
	}
	q.stats.fullCSV++
	if full {
		t.CSV = w.b.String()
		t.CSVLength = len(t.CSV)
	}
	if inline {
		s.block = strings.TrimSuffix(w.b.String(), "\n")
		s.converted = true
		if full {
			return q.charge("text", len(s.block))
		}
	}
	return nil
}

func (q *extraction) visibleHTML(w io.Writer, n *html.Node) error {
	if err := q.ctx.Err(); err != nil {
		return err
	}
	root, err := q.renderNode(n, n.NextSibling)
	if err != nil {
		return err
	}
	return html.Render(w, root)
}

// Render follows FirstChild and NextSibling. Share original branches wherever
// those links still fit, retaining the original ancestry for namespace checks.
// This view belongs to one render and never changes the indexed page.
func (q *extraction) renderNode(n, next *html.Node) (*html.Node, error) {
	first := n.FirstChild
	if q.Info(n).HasHidden {
		first = nil
		for c := n.LastChild; c != nil; c = c.PrevSibling {
			if err := q.ctx.Err(); err != nil {
				return nil, err
			}
			if q.Info(c).Hidden {
				continue
			}
			var err error
			first, err = q.renderNode(c, first)
			if err != nil {
				return nil, err
			}
		}
	}
	if first == n.FirstChild && next == n.NextSibling {
		return n, nil
	}
	cp := *n
	cp.FirstChild, cp.NextSibling = first, next
	return &cp, nil
}
func (q *extraction) tableHTML(s *tableSource) (string, error) {
	q.stats.outerHTML++
	w := payload{q: q, output: "table HTML"}
	if s.grid == nil {
		if err := q.visibleHTML(&w, s.node); err != nil {
			return "", err
		}
	} else {
		for _, r := range s.grid {
			if err := q.visibleHTML(&w, r.source); err != nil {
				return "", err
			}
		}
	}
	return w.b.String(), nil
}
