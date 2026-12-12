package csvutil

import (
	"encoding/csv"
	"errors"
	"io"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultSentenceRatioThreshold is the default fraction of sentence-like cells
	// above which IsMostlyText classifies a table as predominantly prose.
	DefaultSentenceRatioThreshold = 0.7

	// DefaultTextRatioThreshold is the fallback fraction of non-numeric tokens
	// above which IsMostlyText classifies a table with at least one sentence cell as prose.
	DefaultTextRatioThreshold = 0.90

	sentenceWordRatioThreshold = 0.7
	minWordsForSentence        = 4
	maxUnitHeaderTokens        = 8
)

var unitHeaderPhrases = []string{
	"in thousands",
	"in millions",
	"in billions",
}

// IsMostlyText classifies whether a comma-delimited CSV table is predominantly
// prose rather than numeric/structured data. Numeric tokens, currency symbols,
// zero-dashes, dates, month names, and short financial scale headers are
// counted as non-text.
//
// Two-step decision:
//  1. If no cell qualifies as a sentence (>4 words with >70% non-numeric words),
//     it returns false so short one-liner lookup tables are not treated as prose.
//  2. Otherwise it returns true if the fraction of sentence cells exceeds
//     sentenceRatioThreshold, or if the fraction of text tokens exceeds
//     textRatioThreshold.
func IsMostlyText(csvTable string, sentenceRatioThreshold, textRatioThreshold float64) bool {
	return IsMostlyTextWithDelimiter(csvTable, Comma, sentenceRatioThreshold, textRatioThreshold)
}

// IsMostlyTextWithDelimiter is like IsMostlyText but parses csvTable using
// delimiter (defaulting to ','). Returns false if delimiter is invalid.
func IsMostlyTextWithDelimiter(csvTable string, delimiter rune, sentenceRatioThreshold, textRatioThreshold float64) bool {
	delimiter, err := resolveDelimiter(delimiter)
	if err != nil {
		return false
	}
	reader := csv.NewReader(strings.NewReader(csvTable))
	reader.Comma = delimiter
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.ReuseRecord = true
	return classify(func(yield func([]string) bool) {
		for {
			fields, err := reader.Read()
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil && !errors.Is(err, csv.ErrFieldCount) && !errors.Is(err, csv.ErrQuote) && !errors.Is(err, csv.ErrBareQuote) {
				return
			}
			if len(fields) > 0 && !yield(fields) {
				return
			}
		}
	}, sentenceRatioThreshold, textRatioThreshold)
}

// IsMostlyTextRows classifies cells directly without serializing them to CSV.
func IsMostlyTextRows(rows [][]string, sentenceRatioThreshold, textRatioThreshold float64) bool {
	return classify(slices.Values(rows), sentenceRatioThreshold, textRatioThreshold)
}

func appendFields(dst []string, s string) []string {
	dst = dst[:0]
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b == ' ' || (b >= '\t' && b <= '\r') {
				i++
				continue
			}
		} else {
			r, w := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				i += w
				continue
			}
		}
		start := i
		for i < len(s) {
			b := s[i]
			if b < utf8.RuneSelf {
				if b == ' ' || (b >= '\t' && b <= '\r') {
					break
				}
				i++
			} else {
				r, w := utf8.DecodeRuneInString(s[i:])
				if unicode.IsSpace(r) {
					break
				}
				i += w
			}
		}
		dst = append(dst, s[start:i])
	}
	return dst
}

func classify(rows iter.Seq[[]string], sentenceRatioThreshold, textRatioThreshold float64) bool {
	var totalTokens, textTokens, sentenceCells, totalCells int
	var tokens []string
	for fields := range rows {
		for _, field := range fields {
			trimmed := strings.Trim(field, "\" ")
			tokens = appendFields(tokens, trimmed)
			cellIsUnitHeader := len(tokens) <= maxUnitHeaderTokens && isUnitHeaderCell(trimmed)

			cellTokens := 0
			cellWords := 0

			for i, tok := range tokens {
				totalTokens++
				cellTokens++
				if !cellIsUnitHeader && !isNumericOrDateToken(tok, tokens, i) {
					cellWords++
					textTokens++
				}
			}

			totalCells++
			if cellTokens > minWordsForSentence && float64(cellWords)/float64(cellTokens) > sentenceWordRatioThreshold {
				sentenceCells++
			}
		}
	}

	if totalTokens == 0 || totalCells == 0 {
		return false
	}

	sentenceRatio := float64(sentenceCells) / float64(totalCells)
	if sentenceRatio == 0 {
		return false
	}
	if sentenceRatio > sentenceRatioThreshold {
		return true
	}

	textRatio := float64(textTokens) / float64(totalTokens)
	return textRatio > textRatioThreshold
}

func containsASCIILower(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	limit := len(s) - len(sub)
	first := sub[0]
	for i := 0; i <= limit; i++ {
		if s[i]|0x20 != first {
			continue
		}
		match := true
		for j := 1; j < len(sub); j++ {
			b := s[i+j]
			want := sub[j]
			if want == ' ' {
				if b != ' ' {
					match = false
					break
				}
			} else if b|0x20 != want {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func isUnitHeaderCell(s string) bool {
	if !containsASCIILower(s, "in ") {
		return false
	}
	for _, phrase := range unitHeaderPhrases {
		if containsASCIILower(s, phrase) {
			return true
		}
	}
	return false
}

func finite(s string) bool {
	if s == "" {
		return false
	}
	b0 := s[0]
	if (b0 < '0' || b0 > '9') && b0 != '+' && b0 != '-' && b0 != '.' && b0 != ',' {
		return false
	}
	// Fast path for plain comma-separated integers/decimals without calling
	// strconv.ParseFloat (which allocates *strconv.NumError on non-numbers).
	i := 0
	if b0 == '+' || b0 == '-' {
		i = 1
	}
	digits, dots := 0, 0
	for ; i < len(s); i++ {
		b := s[i]
		switch {
		case b >= '0' && b <= '9':
			digits++
		case b == ',':
		case b == '.':
			dots++
			if dots > 1 {
				return false
			}
		case b == 'e' || b == 'E' || b == 'x' || b == 'X' || b == '_':
			v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
			return err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
		default:
			return false
		}
	}
	if digits == 0 {
		return false
	}
	if digits > 300 {
		v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
		return err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
	}
	return true
}

func isISODate(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	for i := 0; i < 10; i++ {
		if i == 4 || i == 7 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func trimPunct(s string) string {
	if s == "" {
		return ""
	}
	first, last := s[0], s[len(s)-1]
	if first < utf8.RuneSelf && last < utf8.RuneSelf &&
		!unicode.IsPunct(rune(first)) && !unicode.IsPunct(rune(last)) {
		return s
	}
	return strings.TrimFunc(s, unicode.IsPunct)
}

func isMonthLower(s string) bool {
	switch s {
	case "january", "february", "march", "april", "june",
		"july", "august", "september", "october", "november", "december",
		"jan", "feb", "mar", "apr", "jun",
		"jul", "aug", "sep", "sept", "oct", "nov", "dec":
		return true
	}
	return false
}

func isNumericOrDateToken(s string, tokens []string, i int) bool {
	trimmed := strings.Trim(s, "$,€£¥()-–—−%\"'")
	if trimmed == "" || finite(trimmed) {
		return true
	}
	core := trimPunct(s)
	if len(core) == 10 && isISODate(core) {
		return true
	}
	if len(core) < 3 || len(core) > 9 {
		return false
	}
	var buf [9]byte
	for j := 0; j < len(core); j++ {
		b := core[j]
		if b >= utf8.RuneSelf {
			return false
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		buf[j] = b
	}
	lower := string(buf[:len(core)])
	if lower == "may" {
		if i > 0 && dateComponent(tokens[i-1]) {
			return true
		}
		if i+1 < len(tokens) && dateComponent(tokens[i+1]) {
			return true
		}
		return false
	}
	return isMonthLower(lower)
}

func dateComponent(s string) bool {
	s = trimPunct(s)
	if len(s) != 4 && len(s) > 2 || len(s) == 0 {
		return false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n > 0 && (len(s) == 4 || n <= 31)
}
