package htmldoc

import (
	"bufio"
	"crypto/sha256"
	"io"
	"slices"
	"strings"

	"github.com/mhpenta/htmldoc/internal/tree"
	"golang.org/x/net/html"
)

type Record struct {
	Index            int
	NodeID           NodeID
	Tag, Classes     string
	DirectChildCount int
	Text             string
	TextLength       int
	HTML             string
}
type RecordGroup struct {
	Index                                                    int
	ContainerID                                              NodeID
	ContainerTag, ContainerClasses, RecordTag, RecordClasses string
	RecordCount                                              int
	Label                                                    string
	Preview                                                  []Record
}
type signature struct{ tag, class string }

func signatureOf(n *html.Node) signature {
	tokens := slices.Collect(tree.ClassTokens(strings.ToLower(tree.Attr(n, "class"))))
	slices.Sort(tokens)
	return signature{n.Data, strings.Join(slices.Compact(tokens), ".")}
}

type recordCandidate struct {
	node *html.Node
	size int
}

// Containers are visited in preorder. A measured subtree serves all nested
// candidates; its storage can be released when discovery reaches a sibling.
type recordLengths struct {
	first NodeID
	sizes []int
}

func (q *extraction) group(container *html.Node, lengths *recordLengths) (signature, []recordCandidate) {
	// At least three direct elements are necessary regardless of their text.
	count := 0
	for range q.Elements(container) {
		count++
		if count == 3 {
			break
		}
	}
	if count < 3 {
		return signature{}, nil
	}
	id := q.IDs[container]
	if id < lengths.first || id-lengths.first >= NodeID(len(lengths.sizes)) {
		lengths.first = id
		sizes, err := q.TextLengths(q.ctx, container)
		if err != nil {
			return signature{}, nil
		}
		lengths.sizes = sizes
	}
	groups := make(map[signature][]recordCandidate)
	var order []signature
	total := 0
	for c := range q.Elements(container) {
		if q.ctx.Err() != nil {
			break
		}
		size := lengths.sizes[q.IDs[c]-lengths.first]
		if size < 8 {
			continue
		}
		key := signatureOf(c)
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], recordCandidate{c, size})
		total++
	}
	var bestKey signature
	var best []recordCandidate
	bestScore := 0
	for _, key := range order {
		candidates := groups[key]
		if len(candidates) < 3 || len(candidates)*5 < 3*total {
			continue
		}
		low, high, size := -1, 0, 0
		valid := true
		for _, r := range candidates {
			count := 0
			for c := range q.Elements(r.node) {
				if lengths.sizes[q.IDs[c]-lengths.first] > 0 {
					count++
				}
			}
			if low < 0 || count < low {
				low = count
			}
			high = max(high, count)
			size += r.size
			if low == 0 || high-low > 2 {
				valid = false
				break
			}
		}
		score := 10*len(candidates) + size/len(candidates)/20
		if valid && score > bestScore {
			bestKey, best, bestScore = key, candidates, score
		}
	}
	return bestKey, best
}

type checkedWriter struct {
	q *extraction
	w io.Writer
}

func (w checkedWriter) Write(b []byte) (int, error) {
	if err := w.q.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(b)
}
func (q *extraction) records() ([]RecordGroup, error) {
	out := []RecordGroup{}
	for n := q.root.Parent; n != nil; n = n.Parent {
		if tree.Is(n, "table") {
			return out, nil
		}
	}
	opts := q.req.Records
	limit, preview := opts.MaxGroups, opts.PreviewRecords
	if limit == 0 {
		limit = 10
	}
	if preview == 0 {
		preview = 3
	}
	var lengths recordLengths
	seen := make(map[[sha256.Size]byte]bool)
	for i, end := q.IDs[q.root], q.Info(q.root).End; i < end && len(out) < limit; {
		if err := q.ctx.Err(); err != nil {
			return nil, err
		}
		info := q.Nodes[i]
		n := info.Node
		if info.Hidden || n.Type != html.ElementNode || tree.Is(n, "table") || q.claims[n] != nil {
			i = info.End
			continue
		}
		i++
		switch n.Data {
		case "body", "main", "article", "section", "div", "ul", "ol":
		default:
			continue
		}
		if q.hasTable(n) {
			continue
		}
		key, records := q.group(n, &lengths)
		if len(records) == 0 {
			continue
		}
		h := sha256.New()
		w := bufio.NewWriter(checkedWriter{q, h})
		for _, r := range records {
			if err := q.visibleHTML(w, r.node); err != nil {
				return nil, err
			}
		}
		if err := w.Flush(); err != nil {
			return nil, err
		}
		var digest [sha256.Size]byte
		h.Sum(digest[:0])
		if seen[digest] {
			continue
		}
		seen[digest] = true
		container := signatureOf(n)
		g := RecordGroup{Index: len(out), ContainerID: q.IDs[n], ContainerTag: container.tag, ContainerClasses: container.class, RecordTag: key.tag, RecordClasses: key.class, RecordCount: len(records)}
		for _, s := range []string{container.tag, container.class, key.tag, key.class} {
			if err := q.charge("records", len(s)); err != nil {
				return nil, err
			}
		}
		for j, r := range records[:min(len(records), preview)] {
			for _, size := range []int{r.size, len(key.tag), len(key.class)} {
				if err := q.charge("records", size); err != nil {
					return nil, err
				}
			}
			item := Record{Index: j, NodeID: q.IDs[r.node], Tag: key.tag, Classes: key.class, TextLength: r.size, Text: q.Text(q.ctx, r.node, tree.Heuristic)}
			for range q.Elements(r.node) {
				item.DirectChildCount++
			}
			if opts.IncludeHTML {
				q.stats.outerHTML++
				w := payload{q: q, output: "record HTML"}
				if err := q.visibleHTML(&w, r.node); err != nil {
					return nil, err
				}
				item.HTML = w.b.String()
			}
			if j == 0 {
				if err := q.charge("records", r.size); err != nil {
					return nil, err
				}
				g.Label = item.Text
			}
			g.Preview = append(g.Preview, item)
		}
		out = append(out, g)
	}
	return out, nil
}
