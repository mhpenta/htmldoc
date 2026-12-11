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

var monthTokens = []string{
	"january", "february", "march", "april", "june",
	"july", "august", "september", "october", "november", "december",
	"jan", "feb", "mar", "apr", "jun",
	"jul", "aug", "sep", "sept", "oct", "nov", "dec",
}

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

func classify(rows iter.Seq[[]string], sentenceRatioThreshold, textRatioThreshold float64) bool {
	var totalTokens, textTokens, sentenceCells, totalCells int
	for fields := range rows {
		for _, field := range fields {
			trimmed := strings.Trim(field, "\" ")
			tokens := strings.Fields(trimmed)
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

func isUnitHeaderCell(s string) bool {
	lower := strings.ToLower(s)
	for _, phrase := range unitHeaderPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

func finite(s string) bool {
	v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	return err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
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

func isNumericOrDateToken(s string, tokens []string, i int) bool {
	trimmed := strings.Trim(s, "$,€£¥()-–—−%\"'")
	if trimmed == "" || finite(trimmed) {
		return true
	}
	lower := strings.ToLower(strings.TrimFunc(s, unicode.IsPunct))
	if isISODate(lower) {
		return true
	}
	if lower == "may" {
		for _, j := range []int{i - 1, i + 1} {
			if j >= 0 && j < len(tokens) && dateComponent(tokens[j]) {
				return true
			}
		}
		return false
	}
	for _, month := range monthTokens {
		if lower == month {
			return true
		}
	}
	return false
}

func dateComponent(s string) bool {
	s = strings.TrimFunc(s, unicode.IsPunct)
	if len(s) != 4 && len(s) > 2 {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(s)
	return err == nil && n > 0 && (len(s) == 4 || n <= 31)
}
