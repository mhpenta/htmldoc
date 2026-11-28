package htmldoc

import (
	"strings"
	"unicode"

	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

const maxWidth = 2000

// One immutable origin represents every slot occupied by an authored cell.
type origin struct {
	cell, row, group  *html.Node
	text, scope       string
	start, end, until int
}
type expandedRow struct {
	values                []string
	columnHeaders, onlyTD bool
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
					value = q.Text(q.ctx, c.node, tree.Heuristic)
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

	var nodes []*html.Node
	q.Walk(q.ctx, s.node, func(n *html.Node) bool {
		if tree.Is(n, "tr") {
			nodes = append(nodes, n)
			return false
		}
		return n == s.node || !tree.Is(n, "table")
	})
	cellText := tree.Cell
	if q.req.TableRules.Clean == CleanFinancial {
		cellText = tree.FinancialCell
	}
	var expanded []expandedRow
	var layout cleanLayout
	labels := indentedLabels{end: maxWidth}
	var edges [maxWidth + 1]bool
	var valueStarts [maxWidth + 1]bool
	var shortestEnd [maxWidth + 1]int
	var measureStarts [maxWidth + 1]bool
	hasSpanCollision := false
	var slots []*origin
	var carried []*origin
	width, groupEnd := 0, 0
	for i, n := range nodes {
		if err := q.ctx.Err(); err != nil {
			return nil, 0, err
		}
		if i == groupEnd {
			groupEnd++
			for groupEnd < len(nodes) && nodes[groupEnd].Parent == n.Parent {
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
		for c := range q.Elements(n) {
			if !tree.Is(c, "td") && !tree.Is(c, "th") {
				continue
			}
			colspan := spanValue(tree.Attr(c, "colspan"), 1000, 1)
			rowspan := spanValue(tree.Attr(c, "rowspan"), min(65534, groupEnd-i), groupEnd-i)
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
			value := q.Text(q.ctx, c, cellText)
			if err := q.spend(s.id, 16+len(value), colspan); err != nil {
				return nil, 0, err
			}
			o := &origin{c, n, n.Parent, value, strings.ToLower(strings.TrimSpace(tree.Attr(c, "scope"))), cursor, cursor + colspan, i + rowspan}
			edges[o.start], edges[o.end] = true, true
			if !blank(value) {
				valueStarts[o.start] = true
				if shortestEnd[o.start] == 0 || o.end < shortestEnd[o.start] {
					shortestEnd[o.start] = o.end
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
			if blank(o.text) {
				continue
			}
			if k == o.start && second == nil {
				if first == nil {
					first = o
				} else {
					second = o
				}
			}
			if !measureStarts[k] && k == o.start && o.end == k+1 && o != first && first != nil && numeric(o.text) {
				measureStarts[k] = true
			}
			// Keep the source interval so the financial cleaner can distinguish
			// one spanning cell from two independently authored equal values.
			if k == o.start && o.end-o.start > 1 && q.req.TableRules.Clean == CleanFinancial {
				if layout.spans == nil {
					layout.spans = make(map[int][]*origin)
				}
				layout.spans[len(expanded)] = append(layout.spans[len(expanded)], o)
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
			if q.req.TableRules.Clean == CleanFinancial {
				labels.observe(first, second, row.columnHeaders)
			}
			expanded = append(expanded, row)
		}
	}
	var columns []int
	// Keep one column per position where a visible value starts. This removes
	// filing layout spacers while preserving separately authored equal values.
	// A malformed crossing span keeps its original gaps and placement.
	if !hasSpanCollision && q.req.TableRules.Clean == CleanFinancial {
		labels.compact(valueStarts[:width])
		// A heading can start one slot before its measure. Drop that slot
		// only if every cell starting there covers the adjacent, independently
		// authored number. Walk backwards so the surviving slot is known.
		next := width
		for j := width - 1; j >= 0; j-- {
			if valueStarts[j] {
				if next == j+1 && shortestEnd[j] > next && measureStarts[next] {
					valueStarts[j] = false
				} else {
					next = j
				}
			}
		}
		edges = valueStarts
	}
	for j := 0; j < width; j++ {
		if edges[j] {
			columns = append(columns, j)
		}
	}
	rows := make([][]string, 0, len(expanded))
	headers := 0
	for i, r := range expanded {
		if err := q.ctx.Err(); err != nil {
			return nil, 0, err
		}
		row := make([]string, len(columns))
		for j, col := range columns {
			if col < len(r.values) {
				row[j] = r.values[col]
			}
		}
		rows = append(rows, row)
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
