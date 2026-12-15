package chunk

import "github.com/mhpenta/htmldoc"

// tablePrefixEnd is the first eligible break in an outer table. Skipping
// whole rows by offset also skips all the rows of any nested layout table.
func tablePrefixEnd(sm *htmldoc.SourceMap, index, target int) int {
	table := sm.Blocks[index]
	// Divide the table size (rounded up) rather than multiplying a
	// caller-supplied target that may be close to the maximum int.
	size := table.End - table.Start
	if 1+(size-1)/target <= 3 {
		return table.End
	}

	cursor := table.Start
	explicit := false
	rows := 0
	for i := index + 1; i < len(sm.Blocks); i++ {
		b := sm.Blocks[i]
		if b.Start >= table.End {
			break
		}
		if b.Start < cursor || b.Start == b.End {
			continue
		}
		if b.Tag == "thead" {
			explicit = true
			cursor = b.End
			continue
		}
		if b.Tag != "tr" {
			continue
		}
		cursor = b.End
		if isAllWhitespace(sm.Text[b.Start:b.End]) {
			continue
		}
		if rows == 0 && headerRow(sm, i) {
			explicit = true
			continue
		}
		rows++
		// SEC filings often use only td, even for two levels of column
		// headings. Protect three populated rows in this case, then resume
		// normal row boundaries instead of guessing from financial values.
		if explicit || rows == 3 {
			return cursor
		}
	}
	return table.End
}

// A row label in a th alongside td values is a data row. Blank corner
// cells do not turn a row of column headings into data.
func headerRow(sm *htmldoc.SourceMap, row int) bool {
	header := false
	for i := row + 1; i < len(sm.Blocks); i++ {
		cell := sm.Blocks[i]
		if cell.Start >= sm.Blocks[row].End {
			break
		}
		if cell.Parent != row || cell.Kind != htmldoc.BlockTableCell ||
			isAllWhitespace(sm.Text[cell.Start:cell.End]) {
			continue
		}
		if cell.Tag != "th" {
			return false
		}
		header = true
	}
	return header
}
