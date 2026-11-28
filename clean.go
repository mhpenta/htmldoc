package htmldoc

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/mhpenta/htmldoc/internal/tree"
)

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
	for _, r := range s {
		if r != '\u200b' && !unicode.IsSpace(r) {
			return false
		}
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
	for _, r := range s {
		if !unicode.IsDigit(r) && !strings.ContainsRune(".,()—-", r) {
			return false
		}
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
	spans   map[int][]*origin
}

func (l *cleanLayout) shared(row, col int, value string) bool {
	if l == nil || len(l.columns) == 0 {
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
