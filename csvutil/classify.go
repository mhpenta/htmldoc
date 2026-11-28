package csvutil

import (
	"encoding/csv"
	"errors"
	"io"
	"iter"
	"math"
	"regexp"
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
)

var isoDatePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

var monthTokens = []string{
	"january", "february", "march", "april", "may", "june",
	"july", "august", "september", "october", "november", "december",
	"jan", "feb", "mar", "apr", "jun",
	"jul", "aug", "sep", "sept", "oct", "nov", "dec",
}

var unitHeaderPhrases = []string{
	"in thousands",
	"in millions",
	"in billions",
}

// IsMostlyText classifies whether a CSV table is predominantly prose rather than
// numeric/structured data. Numeric tokens, currency symbols, dates, month names,
// and financial scale headers are counted as non-text.
//
// Two-step decision:
//  1. If no cell qualifies as a sentence (>4 words with >70% non-numeric words),
//     it returns false so short one-liner lookup tables are not treated as prose.
//  2. Otherwise it returns true if the fraction of sentence cells exceeds
//     sentenceRatioThreshold, or if the fraction of text tokens exceeds
//     textRatioThreshold.
func IsMostlyText(csvTable string, sentenceRatioThreshold, textRatioThreshold float64) bool {
	reader := csv.NewReader(strings.NewReader(csvTable))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.ReuseRecord = true
	return classify(func(yield func([]string) bool) {
		for {
			fields, err := reader.Read()
			if errors.Is(err, io.EOF) {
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
			cellIsUnitHeader := isUnitHeaderCell(trimmed)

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

func isNumericOrDateToken(s string, tokens []string, i int) bool {
	trimmed := strings.Trim(s, "$,€£¥()—%\"'")
	if trimmed == "" || finite(trimmed) {
		return true
	}
	lower := strings.ToLower(strings.TrimFunc(s, unicode.IsPunct))
	if isoDatePattern.MatchString(lower) {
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
