package htmldoc

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mhpenta/htmldoc/csvutil"
	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

type TableKind string

const (
	TableHTML    TableKind = "table"
	TableDivGrid TableKind = "grid"
)

// TableID identifies a table source within a parsed page. The zero value has no source.
type TableID struct {
	Kind   TableKind
	NodeID NodeID
}

type Table struct {
	ID, ParentID                 TableID
	SourceNumber                 int // One-based among all <table> elements in the parsed document. Zero for inferred grids.
	PublishedNumber              int // One-based position in the returned table slice.
	RowCount, ColCount           int
	HeaderRows                   int
	Rows                         [][]string
	CSV, CSVPreview, Label, HTML string
	CSVLength                    int
}

// RowsView provides read-only access to the rectangular grid supplied to LabelFunc.
type RowsView struct{ rows [][]string }

func (v RowsView) NumRows() int { return len(v.rows) }
func (v RowsView) NumCols() int {
	if len(v.rows) == 0 {
		return 0
	}
	return len(v.rows[0])
}
func (v RowsView) Cell(row, col int) string { return v.rows[row][col] }

// --- Discovery & planning ---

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
	nodes := q.Nodes
	rootID := q.rootID
	if rootID == 0 {
		rootID = q.IDs[q.root]
	}
	if nodes[rootID].Hidden {
		return q.ctx.Err()
	}
	grids := q.req.TableRules.DivGrids
	for n := q.root.Parent; n != nil; n = n.Parent {
		if tree.Is(n, "table") {
			grids = false
			break
		}
	}
	if grids {
		rootEnd := nodes[rootID].End
		for i := rootID; i < rootEnd; {
			if err := q.ctx.Err(); err != nil {
				return err
			}
			v := nodes[i]
			n := v.Node
			if v.Hidden || n.Type != html.ElementNode || n.Data == "table" || q.claims[n] != nil {
				i = v.End
				continue
			}
			switch n.Data {
			case "div", "section", "article", "main":
				if !v.HasTable {
					q.detectGrid(i)
				}
			}
			i++
		}
	}
	if !nodes[rootID].HasTable && !q.hasDivGrids {
		return q.ctx.Err()
	}
	// Enumerate after grid discovery. A run after an unclaimed sibling must
	// follow any tables discovered inside that sibling.
	var visit func(NodeID, *tableSource)
	visit = func(id NodeID, parent *tableSource) {
		if q.ctx.Err() != nil {
			return
		}
		v := nodes[id]
		if v.Hidden || v.Node.Type != html.ElementNode {
			return
		}
		n := v.Node
		if q.hasDivGrids && n.Data == "div" {
			if s := q.claims[n]; s != nil {
				if s.node == n {
					q.sources = append(q.sources, s)
				}
				return
			}
		}
		if n.Data == "table" {
			s := &tableSource{id: TableID{TableHTML, id}, node: n}
			if parent != nil {
				s.parent = parent.id
				parent.nested = append(parent.nested, s)
			}
			if q.claims == nil {
				q.claims = make(map[*html.Node]*tableSource)
			}
			q.claims[n] = s
			q.sources = append(q.sources, s)
			parent = s
		} else if !v.HasTable && (!q.hasDivGrids || !q.containsClaim[n]) {
			return
		}
		end := v.End
		for c := id + 1; c < end; c = nodes[c].End {
			cv := nodes[c]
			if cv.Hidden || cv.Node.Type != html.ElementNode {
				continue
			}
			if !cv.HasTable && (!q.hasDivGrids || !q.containsClaim[cv.Node] && q.claims[cv.Node] == nil) {
				continue
			}
			visit(c, parent)
		}
	}
	visit(rootID, nil)
	return q.ctx.Err()
}

func (q *extraction) detectGrid(containerID NodeID) {
	nodes := q.Nodes
	container := nodes[containerID].Node
	containerEnd := nodes[containerID].End
	var direct []NodeID
	for c := containerID + 1; c < containerEnd; c = nodes[c].End {
		cv := nodes[c]
		if !cv.Hidden && cv.Node.Type == html.ElementNode && cv.Node.Data == "div" {
			direct = append(direct, c)
		}
	}
	if len(direct) < 3 {
		return
	}
	var rows []gridRow
	for _, wrapped := range []bool{false, true} {
		rows = nil
		width := 0
		for _, srcID := range direct {
			if q.ctx.Err() != nil {
				return
			}
			rowID := srcID
			if wrapped {
				rowID = q.soleDivID(srcID)
				if rowID == 0 {
					continue
				}
			}
			cells, needsInteractive := q.gridCells(rowID, false)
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
			rows = append(rows, gridRow{nodes[srcID].Node, cells})
		}
		if len(rows) >= 3 {
			break
		}
	}
	if len(rows) < 3 {
		var byWidth [13][]gridRow
		for _, srcID := range direct {
			if q.ctx.Err() != nil {
				return
			}
			cells, _ := q.gridCells(srcID, true)
			if len(cells) >= 2 && len(cells) <= 12 {
				byWidth[len(cells)] = append(byWidth[len(cells)], gridRow{nodes[srcID].Node, cells})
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
	if q.claims == nil {
		q.claims = make(map[*html.Node]*tableSource)
	}
	if q.containsClaim == nil {
		q.containsClaim = make(map[*html.Node]bool)
	}
	q.hasDivGrids = true
	var first, run *tableSource
	var firstElement *html.Node
	runs := 0
	i := 0
	for c := containerID + 1; c < containerEnd; c = nodes[c].End {
		if i == len(rows) {
			break
		}
		cv := nodes[c]
		if cv.Hidden {
			continue
		}
		n := cv.Node
		if firstElement == nil && n.Type == html.ElementNode {
			firstElement = n
		}
		if n == rows[i].source {
			if run == nil {
				run = &tableSource{id: TableID{TableDivGrid, c}, node: n}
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
func (q *extraction) soleDivID(id NodeID) NodeID {
	nodes := q.Nodes
	end := nodes[id].End
	var found NodeID
	for c := id + 1; c < end; c = nodes[c].End {
		cv := nodes[c]
		if cv.Hidden {
			continue
		}
		cn := cv.Node
		if cn.Type == html.CommentNode || cn.Type == html.TextNode && strings.TrimSpace(cn.Data) == "" {
			continue
		}
		if found != 0 || cn.Type != html.ElementNode || cn.Data != "div" {
			return 0
		}
		found = c
	}
	return found
}
func (q *extraction) gridCells(rowID NodeID, interactive bool) ([]gridCell, bool) {
	nodes := q.Nodes
	end := nodes[rowID].End
	var cells []gridCell
	drawers := 0
	for c := rowID + 1; c < end; c = nodes[c].End {
		if q.ctx.Err() != nil {
			return nil, false
		}
		cv := nodes[c]
		if cv.Hidden || cv.Node.Type != html.ElementNode || cv.Node.Data != "div" {
			continue
		}
		n := cv.Node
		size := q.TextLenID(q.ctx, c)
		var fallback string
		// A uniform grid keeps every column, including long descriptive ones.
		// Drawer detection applies only once the uniform passes have failed.
		if interactive && q.detailID(c, size) {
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
				cEnd := cv.End
				for ch := c + 1; ch < cEnd; ch = nodes[ch].End {
					if q.ctx.Err() != nil {
						return nil, false
					}
					chv := nodes[ch]
					if !chv.Hidden && chv.Node.Type == html.ElementNode && chv.Node.Data == "div" {
						fallback = tree.Normalize(q.req.TableRules.CellTextFallback(q.ctx, q.Element(q.ctx, chv.Node)))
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
func (q *extraction) detailID(rootID NodeID, size int) bool {
	nodes := q.Nodes
	root := nodes[rootID].Node
	blocks, divs := 0, 0
	img, direct := false, false
	for i, end := rootID+1, nodes[rootID].End; i < end; {
		v := nodes[i]
		if v.Hidden || v.Node.Type != html.ElementNode {
			i = v.End
			continue
		}
		c := v.Node
		switch c.Data {
		case "div":
			divs++
			direct = direct || c.Parent == root
		case "img":
			img = true
			blocks++
		case "p", "ol", "ul", "li", "section", "article":
			blocks++
		}
		i++
	}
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
	nodes := q.Nodes
	links := 0
	count := func(startID NodeID) {
		end := nodes[startID].End
		for i := startID; i < end && q.ctx.Err() == nil; {
			v := nodes[i]
			if v.Hidden || (i != startID && v.Node.Type == html.ElementNode && v.Node.Data == "table") {
				i = v.End
				continue
			}
			if v.Node.Type == html.ElementNode && v.Node.Data == "a" {
				links++
				if links > limit {
					return
				}
			}
			i++
		}
	}
	if s.grid == nil {
		count(s.id.NodeID)
	} else {
		for _, r := range s.grid {
			for _, c := range r.cells {
				count(q.IDs[c.node])
				if links > limit {
					return true
				}
			}
		}
	}
	return links > limit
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

// --- Expansion ---

const maxWidth = 2000

// One immutable origin represents every slot occupied by an authored cell.
type origin struct {
	cell, row, group  *html.Node
	text, scope       string
	start, end, until int
	blank             bool
}
type expandedRow struct {
	values                []string
	columnHeaders, onlyTD bool
}

// expandScratch reuses the fixed-width per-table column arrays across tables in
// a single extraction so narrow tables do not repeatedly zero 24 KB of stack.
type expandScratch struct {
	labels        indentedLabels
	edges         [maxWidth + 1]bool
	valueStarts   [maxWidth + 1]bool
	shortestEnd   [maxWidth + 1]int
	measureStarts [maxWidth + 1]bool
	dirtyWidth    int
}

// Financial statements may right-align the ends of their row-label cells but
// indent their starts. Every nonempty cell in the leading region must cover its
// right edge, so keeping that edge preserves the label at every indent level.
type indentedLabels struct {
	end         int
	besideValue [maxWidth]bool
}

func (l *indentedLabels) observe(first, second *origin, header bool) {
	if l.end <= 1 || first.start >= l.end {
		return
	}
	if strings.IndexFunc(first.text, unicode.IsLetter) == -1 {
		l.end = first.start // A leading amount or accounting mark is a data column.
		return
	}
	l.end = min(l.end, first.end)
	if !header && second != nil && (currency(second.text) || numeric(strings.Trim(second.text, "$£€% "))) {
		l.besideValue[first.start] = true
	}
}

func (l *indentedLabels) compact(starts []bool) {
	last := -1
	indented := false
	for col, present := range starts[:min(l.end, len(starts))] {
		if !present {
			continue
		}
		indented = indented || last >= 0 && l.besideValue[col]
		last = col
	}
	if indented {
		clear(starts[:last])
	}
}

func spanValue(s string, cap, zero int) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 1
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 1
		}
		if n < cap {
			n = min(cap, n*10+int(c-'0'))
		}
	}
	if n == 0 {
		return zero
	}
	return n
}
func (q *extraction) spend(id TableID, size, count int) error {
	if err := q.ctx.Err(); err != nil {
		return err
	}
	left := q.limits.MaxExpandedBytes - q.expanded
	if count > 0 && int64(size) > left/int64(count) {
		return &TableLimitError{id, "expanded bytes", q.limits.MaxExpandedBytes}
	}
	q.expanded += int64(size) * int64(count)
	return nil
}
func (q *extraction) expand(s *tableSource) ([][]string, int, error) {
	if s.grid != nil {
		rows := make([][]string, 0, len(s.grid))
		for _, r := range s.grid {
			row := make([]string, 0, len(r.cells))
			for _, c := range r.cells {
				value := c.fallback
				if value == "" {
					value = q.TextIDBuf(q.ctx, q.IDs[c.node], tree.Heuristic, &q.textBuf)
				}
				if err := q.spend(s.id, 16+len(value), 1); err != nil {
					return nil, 0, err
				}
				row = append(row, normalizeCell(value))
			}
			if nonempty(row) > 0 {
				rows = append(rows, row)
			}
		}
		headers := 0
		if fallbackHeader(rows) {
			headers = 1
		}
		rows, err := clean(q.ctx, rows, headers, q.req.TableRules.Clean, nil, nil)
		return rows, headers, err
	}

	nodes := q.Nodes
	sb := q.expandBuf
	if sb == nil {
		sb = &expandScratch{}
		q.expandBuf = sb
	} else if sb.dirtyWidth > 0 {
		dw := sb.dirtyWidth
		clear(sb.labels.besideValue[:min(dw, maxWidth)])
		clear(sb.edges[:dw+1])
		clear(sb.valueStarts[:dw+1])
		clear(sb.shortestEnd[:dw+1])
		clear(sb.measureStarts[:dw+1])
		sb.dirtyWidth = 0
	}
	sb.labels.end = maxWidth

	var rowIDs []NodeID
	startID := s.id.NodeID
	for i, end := startID+1, nodes[startID].End; i < end && q.ctx.Err() == nil; {
		v := nodes[i]
		if v.Hidden {
			i = v.End
			continue
		}
		if v.Node.Type == html.ElementNode {
			if v.Node.Data == "tr" {
				rowIDs = append(rowIDs, i)
				i = v.End
				continue
			}
			if v.Node.Data == "table" {
				i = v.End
				continue
			}
		}
		i++
	}

	cleanFinancial := q.req.TableRules.Clean == CleanFinancial
	cellText := tree.Cell
	if cleanFinancial {
		cellText = tree.FinancialCell
	}
	var expanded []expandedRow
	var layout cleanLayout
	hasSpanCollision := false
	var slots []*origin
	var carried []*origin
	width, groupEnd := 0, 0
	for i, rowID := range rowIDs {
		if err := q.ctx.Err(); err != nil {
			return nil, 0, err
		}
		n := nodes[rowID].Node
		if i == groupEnd {
			groupEnd++
			for groupEnd < len(rowIDs) && nodes[rowIDs[groupEnd]].Node.Parent == n.Parent {
				groupEnd++
			}
		}
		slots = slots[:0]
		cursor := 0
		// A span stays in one interval until its last row, even on malformed overlap.
		place := func(o *origin) {
			if o.end > len(slots) {
				slots = append(slots, make([]*origin, o.end-len(slots))...)
			}
			for k := o.start; k < o.end; k++ {
				slots[k] = o
			}
		}
		alive := carried[:0]
		for _, o := range carried {
			if o.until > i {
				place(o)
				alive = append(alive, o)
			}
		}
		carried = alive
		rowEnd := nodes[rowID].End
		for c := rowID + 1; c < rowEnd; c = nodes[c].End {
			cv := nodes[c]
			if cv.Hidden || cv.Node.Type != html.ElementNode {
				continue
			}
			cn := cv.Node
			if cn.Data != "td" && cn.Data != "th" {
				continue
			}
			var colspanStr, rowspanStr, scopeStr string
			for _, a := range cn.Attr {
				switch a.Key {
				case "colspan":
					if colspanStr == "" {
						colspanStr = a.Val
					}
				case "rowspan":
					if rowspanStr == "" {
						rowspanStr = a.Val
					}
				case "scope":
					if scopeStr == "" {
						scopeStr = a.Val
					}
				}
			}
			colspan := 1
			if colspanStr != "" {
				colspan = spanValue(colspanStr, 1000, 1)
			}
			rowspan := 1
			if rowspanStr != "" {
				rowspan = spanValue(rowspanStr, min(65534, groupEnd-i), groupEnd-i)
			}
			for k := cursor; k < min(len(slots), cursor+colspan); k++ {
				if slots[k] != nil {
					// A colspan crossing a reserved rowspan must move as a unit.
					hasSpanCollision = hasSpanCollision || k > cursor
					cursor = slots[k].end
					k = cursor - 1
				}
			}
			if cursor+colspan > maxWidth {
				return nil, 0, &TableLimitError{s.id, "width", maxWidth}
			}
			value := q.TextIDBuf(q.ctx, c, cellText, &q.textBuf)
			if err := q.spend(s.id, 16+len(value), colspan); err != nil {
				return nil, 0, err
			}
			if scopeStr != "" {
				scopeStr = strings.ToLower(strings.TrimSpace(scopeStr))
			}
			isBlank := blank(value)
			o := &origin{cn, n, n.Parent, value, scopeStr, cursor, cursor + colspan, i + rowspan, isBlank}
			if o.end > sb.dirtyWidth {
				sb.dirtyWidth = o.end
			}
			sb.edges[o.start], sb.edges[o.end] = true, true
			if !isBlank {
				sb.valueStarts[o.start] = true
				if sb.shortestEnd[o.start] == 0 || o.end < sb.shortestEnd[o.start] {
					sb.shortestEnd[o.start] = o.end
				}
			}
			place(o)
			cursor = o.end
			if rowspan > 1 {
				if err := q.spend(s.id, 16, rowspan-1); err != nil {
					return nil, 0, err
				}
				carried = append(carried, o)
			}
		}
		if len(slots) > width {
			if err := q.spend(s.id, 16*(len(slots)-width), i); err != nil {
				return nil, 0, err
			}
			width = len(slots)
		}
		if err := q.spend(s.id, 16, width-len(slots)); err != nil {
			return nil, 0, err
		}
		row := expandedRow{columnHeaders: true, onlyTD: true}
		var first, second *origin
		for k, o := range slots {
			if o == nil {
				if err := q.spend(s.id, 16, 1); err != nil {
					return nil, 0, err
				}
				continue
			}
			if o.row != n && k == o.start {
				if err := q.spend(s.id, 16+len(o.text), o.end-o.start); err != nil {
					return nil, 0, err
				}
			}
			if o.cell.Data != "td" {
				row.onlyTD = false
			}
			if o.blank {
				continue
			}
			if k == o.start && second == nil {
				if first == nil {
					first = o
				} else {
					second = o
				}
			}
			if !sb.measureStarts[k] && k == o.start && o.end == k+1 && o != first && first != nil && numeric(o.text) {
				sb.measureStarts[k] = true
			}
			// Keep the source interval so the financial cleaner can distinguish
			// one spanning cell from two independently authored equal values.
			if k == o.start && o.end-o.start > 1 && cleanFinancial {
				layout.add(len(expanded), o)
			}
			if row.values == nil {
				row.values = make([]string, len(slots))
			}
			row.values[k] = o.text
			if o.cell.Data != "th" || o.scope != "" && o.scope != "col" && o.scope != "colgroup" {
				row.columnHeaders = false
			}
		}
		if row.values != nil {
			row.columnHeaders = row.columnHeaders || tree.Is(n.Parent, "thead")
			if cleanFinancial {
				sb.labels.observe(first, second, row.columnHeaders)
			}
			expanded = append(expanded, row)
		}
	}

	var columns []int
	// Keep one column per position where a visible value starts. This removes
	// filing layout spacers while preserving separately authored equal values.
	// A malformed crossing span keeps its original gaps and placement.
	keepEdges := &sb.edges
	if !hasSpanCollision && cleanFinancial {
		sb.labels.compact(sb.valueStarts[:width])
		// A heading can start one slot before its measure. Drop that slot
		// only if every cell starting there covers the adjacent, independently
		// authored number. Walk backwards so the surviving slot is known.
		next := width
		for j := width - 1; j >= 0; j-- {
			if sb.valueStarts[j] {
				if next == j+1 && sb.shortestEnd[j] > next && sb.measureStarts[next] {
					sb.valueStarts[j] = false
				} else {
					next = j
				}
			}
		}
		keepEdges = &sb.valueStarts
	}
	for j := 0; j < width; j++ {
		if keepEdges[j] {
			columns = append(columns, j)
		}
	}

	numCols := len(columns)
	rows := make([][]string, len(expanded))
	backing := make([]string, len(expanded)*numCols)
	headers := 0
	for i, r := range expanded {
		if err := q.ctx.Err(); err != nil {
			return nil, 0, err
		}
		row := backing[i*numCols : (i+1)*numCols : (i+1)*numCols]
		for j, col := range columns {
			if col < len(r.values) {
				row[j] = r.values[col]
			}
		}
		rows[i] = row
		if i == headers && r.columnHeaders {
			headers++
		}
	}
	if headers == 0 && len(expanded) > 0 && expanded[0].onlyTD && fallbackHeader(rows) {
		headers = 1
	}
	if len(layout.spans) > 0 {
		layout.columns = columns
	}
	rows, err := clean(q.ctx, rows, headers, q.req.TableRules.Clean, &layout, nil)
	return rows, headers, err
}

// --- Cleaning ---

// CleanRows returns an owned rectangular copy of rows cleaned according to mode.
// With no HTML provenance, the first nonblank row uses the same header heuristic
// as inferred div grids.
func CleanRows(rows [][]string, mode CleanMode) ([][]string, error) {
	if mode > CleanMinimal {
		return nil, ErrInvalidOptions
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r))
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		row := make([]string, width)
		for i, v := range r {
			row[i] = normalizeCell(v)
		}
		if nonempty(row) > 0 {
			out = append(out, row)
		}
	}
	headers := 0
	if fallbackHeader(out) {
		headers = 1
	}
	return clean(context.Background(), out, headers, mode, nil, nil)
}
func normalizeCell(s string) string {
	if blank(s) {
		return ""
	}
	return tree.Normalize(s)
}
func blank(s string) bool {
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b != ' ' && !(b >= '\t' && b <= '\r') {
				return false
			}
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if r != '\u200b' && !unicode.IsSpace(r) {
			return false
		}
		i += w
	}
	return true
}
func nonempty(row []string) int {
	n := 0
	for _, s := range row {
		if s != "" {
			n++
		}
	}
	return n
}
func numeric(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if (b < '0' || b > '9') && b != '.' && b != ',' && b != '(' && b != ')' && b != '-' {
				return false
			}
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsDigit(r) && r != '—' {
			return false
		}
		i += w
	}
	return true
}
func fallbackHeader(rows [][]string) bool {
	if len(rows) < 2 {
		return false
	}
	for _, s := range rows[0] {
		if numeric(s) {
			return false
		}
	}
	return true
}
func conflicting(rows [][]string, headers, l, r int) bool {
	for _, row := range rows[:headers] {
		if row[l] != "" && row[r] != "" && row[l] != row[r] {
			return true
		}
	}
	return false
}
func stripParens(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "(", ""), ")", "") }
func splitNegative(left, right string) bool {
	return len(left) > 1 && left[0] == '(' && left[len(left)-1] != ')' && len(right) > len(left) && stripParens(left) == stripParens(right)
}
func currency(s string) bool { return s == "$" || s == "£" || s == "€" }

type columnPass int

const (
	percent columnPass = iota
	prefix
	closing
	leading
	suffix
)

// columns maps current columns back to expanded HTML coordinates.
type cleanLayout struct {
	columns []int
	spans   [][]*origin // indexed by expanded row
}

func (l *cleanLayout) add(row int, o *origin) {
	if row >= len(l.spans) {
		grown := make([][]*origin, row+1)
		copy(grown, l.spans)
		l.spans = grown
	}
	l.spans[row] = append(l.spans[row], o)
}

func (l *cleanLayout) shared(row, col int, value string) bool {
	if l == nil || len(l.columns) == 0 || row >= len(l.spans) {
		return false
	}
	left, right := l.columns[col-1], l.columns[col]
	spans := l.spans[row] // Disjoint source intervals in physical column order.
	i := sort.Search(len(spans), func(i int) bool { return spans[i].end > left })
	return i < len(spans) && spans[i].start <= left && spans[i].end > right && spans[i].text == value
}
func clean(ctx context.Context, rows [][]string, headers int, mode CleanMode, layout *cleanLayout, trace func(string, RowsView)) ([][]string, error) {
	if len(rows) == 0 {
		return rows, nil
	}
	width := len(rows[0])
	keep := make([]bool, width)
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for j, v := range row {
			keep[j] = keep[j] || v != ""
		}
	}
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out := row[:0]
		for j, v := range row {
			if keep[j] {
				out = append(out, v)
			}
		}
		rows[i] = out
	}
	if layout != nil && len(layout.columns) > 0 {
		cols := layout.columns[:0]
		for j, c := range layout.columns {
			if keep[j] {
				cols = append(cols, c)
			}
		}
		layout.columns = cols
	}
	if trace != nil {
		trace("empty columns", RowsView{rows})
	}
	if mode == CleanMinimal {
		return rows, nil
	}
	for _, pass := range []columnPass{percent, prefix, closing, leading, suffix} {
		if pass == suffix {
			rows = collapse(ctx, rows, headers)
			layout = nil // Row collapse invalidates the original row indices in spans.
			if trace != nil {
				trace("adjacent rows", RowsView{rows})
			}
		}
		for col := 1; col < len(rows[0]); col++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			merge, stop := mergeable(ctx, rows[headers:], col, pass, headers, layout)
			if stop {
				break
			}
			if !merge || conflicting(rows, headers, col-1, col) {
				continue
			}
			for i, row := range rows {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				left, right := row[col-1], row[col]
				switch {
				case i < headers:
					if left == "" {
						row[col-1] = right
					}
				case left == right && (pass != percent || layout.shared(i, col, left)):
				case pass == prefix && splitNegative(left, right):
					row[col-1] = right
				default:
					row[col-1] = left + right
				}
				rows[i] = slices.Delete(row, col, col+1)
			}
			if layout != nil && len(layout.columns) > 0 {
				layout.columns = slices.Delete(layout.columns, col, col+1)
			}
			col--
		}
		if trace != nil {
			trace([...]string{"percent suffix", "currency prefix", "closing parenthesis", "leading labels", "final suffix"}[pass], RowsView{rows})
		}
	}
	return rows, ctx.Err()
}

func mergeable(ctx context.Context, data [][]string, col int, pass columnPass, headers int, layout *cleanLayout) (bool, bool) {
	evidence, leftOnly, rightOnly, conflict := false, false, false, false
	for i, row := range data {
		if i%256 == 0 && ctx.Err() != nil {
			return false, true
		}
		l, r := row[col-1], row[col]
		switch pass {
		case leading:
			if numeric(r) && l != r {
				return false, true
			}
			if numeric(l) && l != r {
				return false, true
			}
			leftOnly = leftOnly || l != "" && r == ""
			rightOnly = rightOnly || l == "" && r != ""
			conflict = conflict || l != "" && r != "" && l != r
		case prefix:
			if r == "" {
				continue
			}
			if l == r {
				// A real span can cover both accounting slots, including in a
				// heading or an NA cell. Separate equal observations veto the merge.
				if layout != nil && !layout.shared(headers+i, col, l) {
					return false, false
				}
				if layout == nil && headers == 0 && !numeric(r) {
					return false, false
				}
				if layout != nil && (currency(l) || strings.HasPrefix(l, "(")) {
					evidence = true
				}
				continue
			}
			if !numeric(r) {
				return false, false
			}
			if currency(l) || splitNegative(l, r) {
				evidence = true
			} else if l != "" {
				return false, false
			}
		case percent:
			if r != "%" {
				return false, false
			}
			evidence = evidence || l != r || layout.shared(headers+i, col, l)
		case closing, suffix:
			if r == "" || r == l {
				continue
			}
			if r != ")" && r != ")%" && (pass != suffix || r != "%") {
				return false, false
			}
			evidence = true
		}
	}
	if pass == leading {
		return leftOnly && rightOnly && !conflict, false
	}
	return evidence, false
}

func collapse(ctx context.Context, rows [][]string, headers int) [][]string {
	// Compact from the end, so a newly merged row can absorb its predecessor.
	write := len(rows)
	for i := len(rows) - 1; i >= headers; i-- {
		if ctx.Err() != nil {
			return rows
		}
		prev := rows[i]
		if write < len(rows) {
			cur := rows[write]
			equal, gap, conflict := false, false, false
			for j, a := range prev {
				b := cur[j]
				switch {
				case a == b:
					equal = equal || a != ""
				case a == "" || b == "":
					gap = true
				default:
					conflict = true
				}
				if conflict {
					break
				}
			}
			if equal && gap && !conflict {
				dest, src := prev, cur
				if nonempty(cur) > nonempty(prev) {
					dest, src = cur, prev
				}
				for j, v := range src {
					if dest[j] == "" {
						dest[j] = v
					}
				}
				rows[write] = dest
				continue
			}
		}
		write--
		rows[write] = prev
	}
	n := copy(rows[headers:], rows[write:])
	return rows[:headers+n]
}

// --- Labeling ---

func (q *extraction) firstChildID(id NodeID, tag string) NodeID {
	nodes := q.Nodes
	end := nodes[id].End
	for c := id + 1; c < end; c = nodes[c].End {
		cv := nodes[c]
		if !cv.Hidden && cv.Node.Type == html.ElementNode && cv.Node.Data == tag {
			return c
		}
	}
	return 0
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
		if c := q.firstChildID(s.id.NodeID, "caption"); c != 0 {
			label = q.TextIDBuf(q.ctx, c, tree.Label, &q.textBuf)
		}
	}
	if label == "" {
		label = q.ariaLabel(n)
	}
	if label == "" && s.labelContainer != nil {
		label = q.ariaLabel(s.labelContainer)
	}
	if label == "" && n != q.root && tree.Is(n.Parent, "figure") {
		if c := q.firstChildID(q.IDs[n.Parent], "figcaption"); c != 0 {
			label = q.TextIDBuf(q.ctx, c, tree.Label, &q.textBuf)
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
	var labelledBy, ariaLabel string
	for _, a := range n.Attr {
		switch a.Key {
		case "aria-labelledby":
			if labelledBy == "" {
				labelledBy = a.Val
			}
		case "aria-label":
			if ariaLabel == "" {
				ariaLabel = a.Val
			}
		}
	}
	if labelledBy != "" {
		var parts []string
		for id := range strings.FieldsSeq(labelledBy) {
			if c := q.byID(id); c != nil {
				if v := q.TextIDBuf(q.ctx, q.IDs[c], tree.Label, &q.textBuf); v != "" {
					parts = append(parts, v)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	if ariaLabel == "" {
		return ""
	}
	return tree.Normalize(ariaLabel)
}
func (q *extraction) preceding(n *html.Node) string {
	nodes := q.Nodes
	var parts []string
	size := 0
outer:
	for ; n != q.root && n != nil && !tree.Is(n, "body"); n = n.Parent {
		for c := n.PrevSibling; c != nil; c = c.PrevSibling {
			if q.ctx.Err() != nil {
				break outer
			}
			if c.Type != html.ElementNode {
				continue
			}
			cID := q.IDs[c]
			cv := nodes[cID]
			if cv.Hidden {
				continue
			}
			if c.Data == "svg" || c.Data == "nav" || c.Data == "aside" {
				continue
			}
			if cv.HasTable || q.containsClaim[c] || q.claims[c] != nil {
				break outer
			}
			v := q.TextIDBuf(q.ctx, cID, tree.Label, &q.textBuf)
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
				cEnd := cv.End
				for ch := cID + 1; ch < cEnd; ch = nodes[ch].End {
					chv := nodes[ch]
					if chv.Hidden || chv.Node.Type != html.ElementNode {
						continue
					}
					count++
					heading = blockKind(chv.Node.Data) == BlockHeading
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

// --- Output encoding ---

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
	limitRows := rows
	if !full && !inline {
		limitRows = rows[:preview]
	}
	est := 0
	for _, row := range limitRows {
		for _, cell := range row {
			est += len(cell) + 1
		}
	}
	if rem := q.limits.MaxOutputBytes - q.output; est > 0 && rem > 0 {
		w.b.Grow(int(min(int64(est), rem)))
	}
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
