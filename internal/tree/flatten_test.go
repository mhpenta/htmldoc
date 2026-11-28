package tree

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/net/html"
)

func hiddenAttr(n *html.Node) bool {
	for _, a := range n.Attr {
		if a.Key == "hidden" {
			return true
		}
	}
	return n.Data == "head" || n.Data == "script" || n.Data == "style" || n.Data == "title"
}

// visibleText returns the visible non-space characters in sorted order.
// Dropping wrappers legitimately changes block boundaries, and under misnested
// formatting it can move a block, because the adoption agency algorithm counts
// the elements it passes. It must never change which text is visible.
func visibleText(n *html.Node) string {
	var text []rune
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && hiddenAttr(n) {
			return
		}
		if n.Type == html.TextNode {
			for _, r := range n.Data {
				if !unicode.IsSpace(r) {
					text = append(text, r)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	slices.Sort(text)
	return string(text)
}

var fragments = []string{
	"<div>", "</div>", "<span>", "</span>", "<b>", "</b>", "<font>", "</font>",
	"<p>", "</p>", "<section hidden>", "</section>", "<div hidden>", "<i hidden>", "</i>",
	"<ul><li>", "<li>", "</ul>", "<table><tr><td>", "</td><td>", "</td></tr></table>",
	"<ix:nonnumeric>", "</ix:nonnumeric>", "<center>", "</center>", "<br>",
	"<h1 hidden>", "<h2>", "</h2>", "<dl><dt>", "<dd>", "</dl>",
}

// Between the flattening threshold and the parser's limit, the original
// document still parses. The flattened document must show the same text.
func checkFlatten(t *testing.T, program []byte) {
	t.Helper()
	var b strings.Builder
	b.WriteString("<html><body>" + strings.Repeat("<div>", 405))
	for i, op := range program {
		if i%3 == 0 {
			b.WriteString("w" + strconv.Itoa(i))
		}
		b.WriteString(fragments[int(op)%len(fragments)])
	}
	b.WriteString("end")
	raw := []byte(b.String())
	want, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return // too deep for the oracle
	}
	flat, err := flatten(t.Context(), raw, math.MaxInt64, hiddenAttr)
	if err != nil {
		if err.Error() == "ambiguous recovery boundary" {
			return // rejected rather than guessed
		}
		t.Fatalf("flatten: %v\n%s", err, raw[405*5+12:])
	}
	got, err := html.Parse(bytes.NewReader(flat))
	if err != nil {
		t.Fatalf("parse flattened: %v", err)
	}
	if w, g := visibleText(want), visibleText(got); w != g {
		t.Fatalf("visible text differs\ninput: %s\nwant: %s\ngot:  %s\nflat: %s", raw[405*5+12:], w, g, bytes.TrimLeft(bytes.TrimPrefix(flat, []byte("<html><body>")), "<div>"))
	}
}

func TestFlattenMatchesParser(t *testing.T) {
	for _, tc := range []string{
		"<head><title>T</title><body><p>Intro</p>",
		"<b><font>bold</b> after</font>",
		"<table><tr><td><font size=2>Revenue</td><td><font>100</td></tr></table>",
		"<section hidden><b>private</section></b><p>after",
		"<section hidden><div>bad</section></div>after",
		"<table><tr><td><p hidden>private</div>still private</td><td>public</td></tr></table>",
		"<font><div>a</font>b</div>c",
		"<span><div>a</span>b</div>c",
		"<ix:nonnumeric><div>a</ix:nonnumeric>b</div>c",
	} {
		raw := []byte("<html><body>" + strings.Repeat("<div>", 405) + tc + "end")
		want, err := html.Parse(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		flat, err := flatten(t.Context(), raw, math.MaxInt64, hiddenAttr)
		if err != nil {
			t.Errorf("%s: %v", tc, err)
			continue
		}
		got, _ := html.Parse(bytes.NewReader(flat))
		if w, g := visibleText(want), visibleText(got); w != g {
			t.Errorf("%s: want %q, got %q", tc, w, g)
		}
	}
}

func FuzzFlattenMatchesParser(f *testing.F) {
	f.Add([]byte{4, 6, 1, 5, 7})
	f.Add([]byte{10, 2, 0, 11, 1})
	f.Add([]byte{18, 6, 19, 20, 7})
	f.Add([]byte{12, 4, 1, 5, 3})
	f.Fuzz(func(t *testing.T, program []byte) {
		if len(program) > 64 {
			return
		}
		checkFlatten(t, program)
	})
}
