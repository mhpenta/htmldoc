package tree

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strings"

	"golang.org/x/net/html"
)

type Recovery struct{ RemovedXBRLHeaders, FlattenedNesting bool }
type reader struct {
	ctx context.Context
	*bytes.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
func depthError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "html: open stack of elements exceeds 512 nodes")
}

func Parse(ctx context.Context, data []byte, limit int64, excluded func(*html.Node) bool) (*Tree, Recovery, error) {
	var rec Recovery
	parse := func(data []byte) (*Tree, error) {
		input, mark, err := markFinancialBreaks(ctx, data)
		if err != nil {
			return nil, err
		}
		root, err := html.Parse(reader{ctx, bytes.NewReader(input)})
		if err != nil {
			return nil, err
		}
		return index(ctx, root, excluded, mark)
	}
	root, err := parse(data)
	if !depthError(err) {
		return root, rec, err
	}
	stripped, err := stripHeaders(ctx, data, excluded)
	if err != nil {
		return nil, rec, err
	}
	if len(stripped) != len(data) {
		rec.RemovedXBRLHeaders = true
		data = stripped
		root, err = parse(data)
		if !depthError(err) {
			return root, rec, err
		}
	}
	capBytes := int64(math.MaxInt64)
	if limit <= math.MaxInt64/2 {
		capBytes = limit * 2
	}
	flat, err := flatten(ctx, data, capBytes, excluded)
	if err != nil {
		return nil, rec, err
	}
	rec.FlattenedNesting = true
	root, err = parse(flat)
	return root, rec, err
}

func stripHeaders(ctx context.Context, data []byte, excluded func(*html.Node) bool) ([]byte, error) {
	z := html.NewTokenizer(reader{ctx, bytes.NewReader(data)})
	var out []byte
	offset, copied, start := 0, 0, 0
	var stack openTags
	ambiguous := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		k := z.Next()
		if k == html.ErrorToken {
			if z.Err() != io.EOF {
				return nil, z.Err()
			}
			break
		}
		prev := offset
		offset += len(z.Raw())
		if k != html.StartTagToken && k != html.EndTagToken && k != html.SelfClosingTagToken {
			continue
		}
		if len(stack.frames) == 0 {
			if k == html.StartTagToken {
				tn, _ := z.TagName()
				if string(tn) == "ix:header" {
					start = prev
					ambiguous = false
					stack.push(frame{name: "ix:header", protected: true})
				}
			}
			continue
		}
		token := z.Token()
		name := token.Data
		if k != html.EndTagToken {
			stack.popFrom(stack.impliedStart(name))
			if !void[name] && !(k == html.SelfClosingTagToken && strings.Contains(name, ":")) {
				stack.push(frame{name: name, protected: excluded(&html.Node{Type: html.ElementNode, Data: name, Attr: token.Attr})})
			}
			continue
		}
		if void[name] {
			continue
		}
		match := stack.latest[name] - 1
		if match < 0 {
			// This end tag may close an ancestor outside the header.
			ambiguous = true
			continue
		}
		stack.popFrom(stack.impliedEnd(match))
		for _, f := range stack.frames[match+1:] {
			if f.protected {
				ambiguous = true
				break
			}
		}
		stack.popFrom(match)
		if match == 0 && !ambiguous {
			out = append(out, data[copied:start]...)
			copied = offset
		}
	}
	if copied == 0 {
		return data, nil
	}
	return append(out, data[copied:]...), nil
}

var errAmbiguous = errors.New("ambiguous recovery boundary")
var optional = words("dd dt li optgroup option p")
var void = words("area base basefont bgsound br col embed frame hr img input keygen link meta param source track wbr")
var wrappers = words("div span font center section article aside header footer nav main figure figcaption")

func flatten(ctx context.Context, data []byte, limit int64, excluded func(*html.Node) bool) ([]byte, error) {
	z := html.NewTokenizer(reader{ctx, bytes.NewReader(data)})
	var out bytes.Buffer
	out.Grow(len(data))
	var stack openTags
	var stray orphans
	// Raw() may be modified by Token(). Slice the original bytes by offset.
	offset := 0
	write := func(s []byte) error {
		if int64(len(s)) > limit-int64(out.Len()) {
			return errors.New("recovery byte limit exceeded")
		}
		out.Write(s)
		return nil
	}
	// closeFrom pops the frames from index from that the parser closes
	// implicitly; orphans stay valid while the frame below index at is open. When
	// the tag responsible is dropped, the final parser will not see it, so kept
	// frames are closed explicitly. Formatting elements stay open instead, since
	// the parser would reconstruct them for later text, and their own end tags
	// are tracked as orphans. Only optional elements have end tags that close
	// exactly one element (</h1> closes any heading, for example), so any other
	// hidden element closed this way is rejected rather than risk moving its
	// boundary.
	closeFrom := func(from, at int, emit bool) error {
		for j := len(stack.frames) - 1; j >= from; j-- {
			f := stack.frames[j]
			if emit && !f.dropped && f.protected && !optional[f.name] {
				return errAmbiguous
			}
			if formatting[f.name] {
				// The parser reconstructs it for later content, and dropped
				// wrappers change when that happens. Closing a table cell or
				// other marker element discards it instead.
				if !f.dropped && f.protected && !clearsFormatting(stack.frames[at:j]) {
					return errAmbiguous
				}
				stray.add(&stack, at, f)
				continue
			}
			if emit && !f.dropped {
				if err := write([]byte("</" + f.name + ">")); err != nil {
					return err
				}
			}
		}
		stack.popFrom(from)
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		k := z.Next()
		if k == html.ErrorToken {
			if z.Err() != io.EOF {
				return nil, z.Err()
			}
			break
		}
		raw := data[offset : offset+len(z.Raw())]
		offset += len(raw)
		switch k {
		case html.StartTagToken, html.SelfClosingTagToken:
			token := z.Token()
			name := token.Data
			if k == html.SelfClosingTagToken && strings.Contains(name, ":") && bytes.HasSuffix(raw, []byte("/>")) {
				if err := write(raw[:len(raw)-2]); err != nil {
					return nil, err
				}
				if err := write([]byte("></" + name + ">")); err != nil {
					return nil, err
				}
				continue
			}
			if tableParts[name] && name != "table" && stack.latest["table"] == 0 {
				// The parser ignores table parts outside a table.
				break
			}
			if stack.startDiverges(name, stray.reconstructs(&stack)) {
				return nil, errAmbiguous
			}
			cut := stack.impliedStart(name)
			protect := excluded(&html.Node{Type: html.ElementNode, Data: name, Attr: token.Attr})
			drop := cut >= 400 && !protect && (wrappers[name] || strings.Contains(name, ":"))
			if err := closeFrom(cut, cut, drop); err != nil {
				return nil, err
			}
			if !void[name] {
				stack.push(frame{name: name, dropped: drop, protected: protect})
				if drop {
					continue
				}
			}
		case html.EndTagToken:
			tn, _ := z.TagName()
			name := string(tn)
			if name == "body" || name == "html" {
				// These change insertion mode; the parser keeps the stack.
				break
			}
			if formatting[name] {
				o, ok := stray.take(&stack, name)
				if ok || stack.latest[name] == 0 {
					if region, seen := stray.reconstructed(&stack, name); seen && reconstructionDiverges(region, !ok || o.dropped) {
						return nil, errAmbiguous
					}
					stray.closed(name)
				}
				if ok {
					if o.dropped {
						continue
					}
					break
				}
			}
			i := stack.latest[name] - 1
			if headings[name] {
				// A heading end tag closes the nearest heading of any level.
				for h := range headings {
					i = max(i, stack.latest[h]-1)
				}
			}
			if i < 0 {
				break
			}
			drop := stack.frames[i].dropped
			if endIgnored(name, stack.frames[i+1:]) {
				if drop {
					continue
				}
				break
			}
			if formatting[name] {
				// Adoption agency: a special element above the formatting element
				// (the furthest block) stays open with everything above it.
				// Formatting elements in between are reopened as clones; other
				// elements in between are closed. A clone of the formatting
				// element goes above the furthest block, and the parser repeats
				// this up to eight times before popping to the last clone.
				// Each pass moves a furthest block out from under the elements
				// in between, which the parser closes or clones depending on how
				// many there are, and the pass limit decides whether anything is
				// popped at the end. Dropped frames change all of that, so no
				// hidden element above the formatting element may depend on it.
				if furthestBlock(stack.frames, i) > 0 && (reconstructionDiverges(stack.frames[i:], false) || hiddenFormatting(stack.frames[i:])) {
					return nil, errAmbiguous
				}
				for pass := 0; pass < 8; pass++ {
					fb := furthestBlock(stack.frames, i)
					if fb == 0 {
						break
					}
					if adoptionDiverges(stack.frames[i : fb+1]) {
						return nil, errAmbiguous
					}
					i = stack.adopt(i, fb)
				}
				if furthestBlock(stack.frames, i) > 0 {
					if drop {
						continue
					}
					break
				}
			}
			if err := closeFrom(i+1, i, drop); err != nil {
				return nil, err
			}
			stack.popFrom(i)
			if drop {
				continue
			}
		}
		if err := write(raw); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}
