package htmldoc

import (
	"slices"
	"strings"

	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

type gridCell struct {
	node     *html.Node
	fallback string
}
type gridRow struct {
	source *html.Node
	cells  []gridCell
}
type tableSource struct {
	id, parent     TableID
	node           *html.Node
	grid           []gridRow
	labelContainer *html.Node // Container whose ARIA label applies to this run.
	nested         []*tableSource
	block          string // formatted records, without the final LF
	converted      bool
}

func (q *extraction) plan() error {
	q.claims = make(map[*html.Node]*tableSource)
	q.containsClaim = make(map[*html.Node]bool)
	grids := q.req.TableRules.DivGrids
	for n := q.root.Parent; n != nil; n = n.Parent {
		if tree.Is(n, "table") {
			grids = false
			break
		}
	}
	if grids {
		q.Walk(q.ctx, q.root, func(n *html.Node) bool {
			if n.Type != html.ElementNode || q.claims[n] != nil || n.Data == "table" {
				return false
			}
			switch n.Data {
			case "div", "section", "article", "main":
				if !q.Info(n).HasTable {
					q.detectGrid(n)
				}
			}
			return true
		})
	}
	// Enumerate after grid discovery. A run after an unclaimed sibling must
	// follow any tables discovered inside that sibling.
	var visit func(*html.Node, *tableSource)
	visit = func(n *html.Node, parent *tableSource) {
		if q.ctx.Err() != nil || q.Info(n).Hidden || n.Type != html.ElementNode {
			return
		}
		if s := q.claims[n]; s != nil {
			if s.node == n {
				q.sources = append(q.sources, s)
			}
			return
		}
		if tree.Is(n, "table") {
			s := &tableSource{id: TableID{TableHTML, q.IDs[n]}, node: n}
			if parent != nil {
				s.parent = parent.id
				parent.nested = append(parent.nested, s)
			}
			q.claims[n] = s
			q.sources = append(q.sources, s)
			parent = s
		}
		for c := range q.Elements(n) {
			visit(c, parent)
		}
	}
	visit(q.root, nil)
	return q.ctx.Err()
}

func (q *extraction) detectGrid(container *html.Node) {
	var direct []*html.Node
	for n := range q.Elements(container) {
		if tree.Is(n, "div") {
			direct = append(direct, n)
		}
	}
	if len(direct) < 3 {
		return
	}
	var rows []gridRow
	for _, wrapped := range []bool{false, true} {
		rows = nil
		width := 0
		for _, src := range direct {
			if q.ctx.Err() != nil {
				return
			}
			row := src
			if wrapped {
				row = q.soleDiv(src)
				if row == nil {
					continue
				}
			}
			cells, needsInteractive := q.gridCells(row, false)
			if needsInteractive {
				rows = nil
				break
			}
			if len(cells) < 2 {
				continue
			}
			if len(cells) > 12 || width != 0 && width != len(cells) {
				rows = nil
				break
			}
			width = len(cells)
			rows = append(rows, gridRow{src, cells})
		}
		if len(rows) >= 3 {
			break
		}
	}
	if len(rows) < 3 {
		var byWidth [13][]gridRow
		for _, src := range direct {
			if q.ctx.Err() != nil {
				return
			}
			cells, _ := q.gridCells(src, true)
			if len(cells) >= 2 && len(cells) <= 12 {
				byWidth[len(cells)] = append(byWidth[len(cells)], gridRow{src, cells})
			}
		}
		rows = nil
		for _, candidates := range byWidth {
			if len(candidates) >= 3 && len(candidates) >= len(rows) {
				rows = candidates
			}
		}
	}
	if len(rows) < 3 {
		return
	}
	var first, run *tableSource
	var firstElement *html.Node
	runs := 0
	i := 0
	for n := range q.Children(container) {
		if i == len(rows) {
			break
		}
		if firstElement == nil && n.Type == html.ElementNode {
			firstElement = n
		}
		if n == rows[i].source {
			if run == nil {
				run = &tableSource{id: TableID{TableDivGrid, q.IDs[n]}, node: n}
				runs++
				if first == nil {
					first = run
				}
			}
			run.grid = append(run.grid, rows[i])
			q.claims[n] = run
			i++
		} else if n.Type == html.ElementNode || n.Type == html.TextNode && strings.TrimSpace(n.Data) != "" {
			run = nil
		}
	}
	if runs == 1 || first.node == firstElement {
		first.labelContainer = container
	}
	for n := container; n != nil && !q.containsClaim[n]; n = n.Parent {
		q.containsClaim[n] = true
		if n == q.root {
			break
		}
	}
}
func (q *extraction) soleDiv(n *html.Node) *html.Node {
	var found *html.Node
	for c := range q.Children(n) {
		if c.Type == html.CommentNode || c.Type == html.TextNode && strings.TrimSpace(c.Data) == "" {
			continue
		}
		if found != nil || !tree.Is(c, "div") {
			return nil
		}
		found = c
	}
	return found
}
func (q *extraction) gridCells(row *html.Node, interactive bool) ([]gridCell, bool) {
	var cells []gridCell
	drawers := 0
	for n := range q.Elements(row) {
		if q.ctx.Err() != nil {
			return nil, false
		}
		if !tree.Is(n, "div") {
			continue
		}
		size := q.TextLen(q.ctx, n)
		var fallback string
		// A uniform grid keeps every column, including long descriptive ones.
		// Drawer detection applies only once the uniform passes have failed.
		if interactive && q.detail(n, size) {
			drawers++
			if drawers > 1 {
				return nil, true
			}
			continue
		}
		if size == 0 && q.req.TableRules.CellTextFallback != nil {
			// Let the interactive pass call the hook once and retain its answer.
			if !interactive {
				return nil, true
			}
			fallback = tree.Normalize(q.req.TableRules.CellTextFallback(q.ctx, q.Element(q.ctx, n)))
			if fallback == "" {
				for child := range q.Elements(n) {
					if q.ctx.Err() != nil {
						return nil, false
					}
					if tree.Is(child, "div") {
						fallback = tree.Normalize(q.req.TableRules.CellTextFallback(q.ctx, q.Element(q.ctx, child)))
						if fallback != "" {
							break
						}
					}
				}
			}
		}
		if size > 0 || fallback != "" {
			cells = append(cells, gridCell{n, fallback})
		}
	}
	return cells, false
}
func (q *extraction) detail(n *html.Node, size int) bool {
	blocks, divs := 0, 0
	img, direct := false, false
	q.Walk(q.ctx, n, func(c *html.Node) bool {
		if c == n {
			return true
		}
		if c.Type != html.ElementNode {
			return false
		}
		switch c.Data {
		case "div":
			divs++
			direct = direct || c.Parent == n
		case "img":
			img = true
			blocks++
		case "p", "ol", "ul", "li", "section", "article":
			blocks++
		}
		return true
	})
	return blocks >= 3 && (size >= 40 || img) || divs >= 4 && direct && size >= 80
}
func (q *extraction) overLinks(s *tableSource) bool {
	rules := q.req.TableRules
	limit := 5
	if rules.NoLinks {
		limit = 0
	} else if rules.MaxLinks != 0 {
		limit = rules.MaxLinks
	}
	if limit < 0 {
		return false
	}
	links := 0
	count := func(root *html.Node) {
		q.Walk(q.ctx, root, func(n *html.Node) bool {
			if links > limit || n != root && tree.Is(n, "table") {
				return false
			}
			if tree.Is(n, "a") {
				links++
			}
			return true
		})
	}
	if s.grid == nil {
		count(s.node)
	} else {
		for _, r := range s.grid {
			for _, c := range r.cells {
				count(c.node)
				if links > limit {
					return true
				}
			}
		}
	}
	return links > limit
}
func (q *extraction) hasTable(n *html.Node) bool {
	return q.Info(n).HasTable || q.containsClaim[n] || q.claims[n] != nil
}

func (q *extraction) buildTables() ([]Table, error) {
	opts := q.req.Tables
	var out []Table
	if opts != nil {
		out = []Table{}
	}
	inline := q.req.Text != nil && !q.req.Text.TablesAsProse
	for _, s := range q.sources {
		if err := q.ctx.Err(); err != nil {
			return nil, err
		}
		if q.overLinks(s) {
			continue
		}
		q.stats.expansions++
		rows, headers, err := q.expand(s)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			continue
		}
		publish := opts != nil && (len(rows) >= 2 || opts.KeepSingleRow)
		if !publish && !inline {
			continue
		}
		t := Table{
			ID:              s.id,
			ParentID:        s.parent,
			SourceNumber:    q.Info(s.node).Ordinal,
			PublishedNumber: len(out) + 1,
			RowCount:        len(rows),
			ColCount:        len(rows[0]),
			HeaderRows:      headers,
		}
		preview := 0
		if publish {
			preview = opts.PreviewRows
			if preview == 0 && opts.PreviewOnly {
				preview = 3
			}
		}
		full := publish && !opts.PreviewOnly
		if err := q.encode(s, rows, &t, full, inline, min(preview, len(rows))); err != nil {
			return nil, err
		}
		if !publish {
			continue
		}
		if !opts.PreviewOnly {
			for _, row := range rows {
				for _, v := range row {
					if err = q.charge("tables", len(v)); err != nil {
						return nil, err
					}
				}
			}
			if opts.LabelFunc != nil && opts.IncludeLabel {
				t.Rows = make([][]string, len(rows))
				for i, row := range rows {
					t.Rows[i] = slices.Clone(row)
				}
			} else {
				t.Rows = rows
			}

		}
		if opts.IncludeLabel {
			t.Label, err = q.label(s, rows)
			if err != nil {
				return nil, err
			}
		}
		if opts.IncludeHTML {
			t.HTML, err = q.tableHTML(s)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, t)
	}
	return out, nil
}
