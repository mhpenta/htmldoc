// Package csvutil provides small, stdlib-only CSV formatting, parsing, and
// prose-vs-data table classification helpers used with htmldoc table output.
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

// ErrInvalidDelimiter is returned when a CSV delimiter is not a valid rune or
// conflicts with CSV quoting or line-ending characters.
var ErrInvalidDelimiter = errors.New("invalid CSV delimiter")

func resolveDelimiter(delimiter rune) (rune, error) {
	if delimiter == 0 {
		delimiter = Comma
	}
	if !utf8.ValidRune(delimiter) || delimiter == utf8.RuneError || delimiter == '"' || delimiter == '\r' || delimiter == '\n' {
		return 0, ErrInvalidDelimiter
	}
	return delimiter, nil
}

// Format encodes a 2D slice of strings as CSV using delimiter (defaulting to ',').
// Fields are quoted when quoteAll is true, when they contain delimiter, quotes,
// or line breaks, or when a single-column row is empty so that ParseWithDelimiter
// round-trips it without dropping the blank line.
func Format(rows [][]string, delimiter rune, quoteAll bool) (string, error) {
	var b strings.Builder
	if err := Write(&b, rows, delimiter, quoteAll, true); err != nil {
		return "", err
	}
	return b.String(), nil
}

func fieldNeedsQuote(col string, delimiter rune) bool {
	if delimiter < utf8.RuneSelf {
		db := byte(delimiter)
		for i := 0; i < len(col); i++ {
			b := col[i]
			if b == db || b == '"' || b == '\r' || b == '\n' {
				return true
			}
		}
		return false
	}
	return strings.ContainsRune(col, delimiter) || strings.ContainsAny(col, "\"\r\n")
}

// Write streams records to w. When finalLF is false, the trailing newline after
// the last row is omitted (useful for inline CSV blocks inside plaintext).
func Write(w io.Writer, rows [][]string, delimiter rune, quoteAll, finalLF bool) error {
	delimiter, err := resolveDelimiter(delimiter)
	if err != nil {
		return err
	}
	delim := string(delimiter)
	sw, isSW := w.(io.StringWriter)
	put := func(s string) error {
		if isSW {
			_, err := sw.WriteString(s)
			return err
		}
		_, err := w.Write([]byte(s))
		return err
	}
	for j, row := range rows {
		for i, col := range row {
			if i > 0 {
				if err := put(delim); err != nil {
					return err
				}
			}
			needsQuote := quoteAll || (len(row) == 1 && col == "") || fieldNeedsQuote(col, delimiter)
			if needsQuote {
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
	delimiter, err := resolveDelimiter(delimiter)
	if err != nil {
		return nil, err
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
