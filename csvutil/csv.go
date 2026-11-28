// Package csvutil provides small, stdlib-only CSV formatting, parsing,
// re-delimiting, and table classification helpers used during HTML extraction.
package csvutil

import (
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	Comma = ','
	Tab   = '\t'
)

// Format encodes a 2D slice of strings as CSV using delimiter (defaulting to ',').
// Fields are quoted when quoteAll is true or when they contain delimiter, quotes,
// or line breaks so that Parse round-trips them cleanly.
func Format(rows [][]string, delimiter rune, quoteAll bool) string {
	var b strings.Builder
	if err := Write(&b, rows, delimiter, quoteAll, true); err != nil {
		return ""
	}
	return b.String()
}

// Write streams records. The caller can omit the final LF for inline blocks.
func Write(w io.Writer, rows [][]string, delimiter rune, quoteAll, finalLF bool) error {
	if delimiter == 0 {
		delimiter = Comma
	}
	if !utf8.ValidRune(delimiter) || delimiter == utf8.RuneError || strings.ContainsRune("\"\r\n", delimiter) {
		return errors.New("invalid CSV delimiter")
	}
	delim := string(delimiter)
	put := func(s string) error { _, err := io.WriteString(w, s); return err }
	for j, row := range rows {
		for i, col := range row {
			if i > 0 {
				if err := put(delim); err != nil {
					return err
				}
			}
			if quoteAll || strings.ContainsRune(col, delimiter) || strings.ContainsAny(col, "\"\r\n") {
				if err := put("\""); err != nil {
					return err
				}
				for {
					before, after, ok := strings.Cut(col, "\"")
					if err := put(before); err != nil {
						return err
					}
					if !ok {
						break
					}
					if err := put("\"\""); err != nil {
						return err
					}
					col = after
				}
				if err := put("\""); err != nil {
					return err
				}
			} else if err := put(col); err != nil {
				return err
			}
		}
		if finalLF || j+1 < len(rows) {
			if err := put("\n"); err != nil {
				return err
			}
		}
	}
	return nil
}

// Parse parses a comma-delimited CSV string into a 2D string slice.
func Parse(input string) ([][]string, error) {
	return ParseWithDelimiter(input, Comma)
}

// ParseWithDelimiter parses a CSV string using delimiter (defaulting to ',').
func ParseWithDelimiter(input string, delimiter rune) ([][]string, error) {
	if delimiter == 0 {
		delimiter = Comma
	}
	reader := csv.NewReader(strings.NewReader(input))
	reader.Comma = delimiter

	var rows [][]string
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, record)
	}
	return rows, nil
}

// ChangeDelimiter re-encodes a comma-delimited CSV string with newDelimiter.
// When ignoreErrors is true, variable field counts and bare/malformed quotes
// are tolerated so extraction can proceed on noisy tables.
func ChangeDelimiter(input string, newDelimiter rune, ignoreErrors bool) (string, error) {
	if newDelimiter == 0 {
		newDelimiter = Comma
	}

	reader := csv.NewReader(strings.NewReader(input))
	if ignoreErrors {
		reader.FieldsPerRecord = -1
		reader.LazyQuotes = true
	}

	var out strings.Builder
	writer := csv.NewWriter(&out)
	writer.Comma = newDelimiter

	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if ignoreErrors && (errors.Is(err, csv.ErrFieldCount) || errors.Is(err, csv.ErrQuote) || errors.Is(err, csv.ErrBareQuote)) {
				if len(record) == 0 {
					continue
				}
			} else {
				return "", err
			}
		}
		if err := writer.Write(record); err != nil {
			return "", err
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return "", err
	}
	return out.String(), nil
}

// AnalyzeColumns inspects the column counts of a CSV string and returns the
// maximum column count across all rows, the first row's column count, and the
// 0-based indices of rows whose column count differs from the first row.
// An invalid delimiter returns zero counts and no row indices.
func AnalyzeColumns(input string, delimiter rune) (maxCols, headerCols int, invalidRows []int) {
	if delimiter == 0 {
		delimiter = Comma
	}
	reader := csv.NewReader(strings.NewReader(input))
	reader.Comma = delimiter

	rowIndex := 0
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, csv.ErrQuote) || errors.Is(err, csv.ErrBareQuote) {
			continue
		}
		if err != nil && !errors.Is(err, csv.ErrFieldCount) {
			break
		}

		n := len(record)
		if rowIndex == 0 {
			headerCols = n
		} else if n != headerCols {
			invalidRows = append(invalidRows, rowIndex)
		}
		if n > maxCols {
			maxCols = n
		}
		rowIndex++
	}
	return maxCols, headerCols, invalidRows
}

// Preview returns at most maxRows CSV records from input, keeping quoted
// multi-line fields intact. Falls back to raw line truncation if input is not
// parseable as CSV.
func Preview(input string, maxRows int) string {
	return PreviewWithDelimiter(input, Comma, maxRows)
}

// PreviewWithDelimiter returns at most maxRows CSV records from input using
// delimiter (defaulting to ',').
func PreviewWithDelimiter(input string, delimiter rune, maxRows int) string {
	if maxRows <= 0 {
		return ""
	}
	if delimiter == 0 {
		delimiter = Comma
	}
	reader := csv.NewReader(strings.NewReader(input))
	reader.Comma = delimiter
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	rows := make([][]string, 0, min(maxRows, 32))
	for len(rows) < maxRows {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			lines := strings.Split(strings.TrimSuffix(input, "\n"), "\n")
			if len(lines) > maxRows {
				lines = lines[:maxRows]
			}
			return strings.Join(lines, "\n")
		}
		rows = append(rows, record)
	}
	return strings.TrimSuffix(Format(rows, delimiter, false), "\n")
}
