package tree

import (
	"bytes"
	"context"
	"io"

	"golang.org/x/net/html"
)

// Parse accepts only valid UTF-8. This single byte cannot be authored or
// produced by decoding an HTML entity. The tokenizer preserves it in attribute
// names, so indexing can recover the break spelling before exposing the DOM.
const breakMarker = "\xff"
const closedBreak = "<br/>"
const markedBreak = "<br " + breakMarker + "/>"

func markFinancialBreaks(ctx context.Context, raw []byte) ([]byte, bool, error) {
	if !bytes.Contains(raw, []byte(closedBreak)) {
		return raw, false, nil
	}
	var out bytes.Buffer
	copied, offset := 0, 0
	z := html.NewTokenizer(reader{ctx, bytes.NewReader(raw)})
	for {
		token := z.Next()
		if token == html.ErrorToken {
			if err := z.Err(); err != io.EOF {
				return nil, false, err
			}
			break
		}
		end := offset + len(z.Raw())
		if token == html.SelfClosingTagToken && end-offset == len(closedBreak) && string(raw[offset:end]) == closedBreak {
			if copied == 0 {
				out.Grow(len(raw) + 64)
			}
			out.Write(raw[copied:offset])
			out.WriteString(markedBreak)
			copied = end
		}
		offset = end
	}
	if copied == 0 {
		return raw, false, nil
	}
	out.Write(raw[copied:])
	return out.Bytes(), true, nil
}
