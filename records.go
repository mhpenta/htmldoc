package htmldoc

import (
	"bufio"
	"crypto/sha256"
	"hash"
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

func signatureOf(n *html.Node, buf *[]string) signature {
	raw := tree.Attr(n, "class")
	if raw == "" {
		return signature{n.Data, ""}
	}
	tokens := (*buf)[:0]
	for tok := range tree.ClassTokens(strings.ToLower(raw)) {
		tokens = append(tokens, tok)
	}
	slices.Sort(tokens)
	res := strings.Join(slices.Compact(tokens), ".")
	*buf = tokens[:0]
	return signature{n.Data, res}
}

type recordCandidate struct {
	id   NodeID
	node *html.Node
	size int
}

// Containers are visited in preorder. A measured subtree serves all nested
// candidates; its storage can be released when discovery reaches a sibling.
type recordLengths struct {
	first NodeID
	sizes []int
}

type recordScratch struct {
	sigIdx  map[signature]int
	order   []signature
	buckets [][]recordCandidate
	tokens  []string
}

func (q *extraction) group(containerID NodeID, lengths *recordLengths, scratch *recordScratch) (signature, []recordCandidate) {
	nodes := q.Nodes
	containerEnd := nodes[containerID].End
	// At least three direct elements are necessary regardless of their text.
	count := 0
	for c := containerID + 1; c < containerEnd; c = nodes[c].End {
		cv := nodes[c]
		if !cv.Hidden && cv.Node.Type == html.ElementNode {
			count++
			if count == 3 {
				break
			}
		}
	}
	if count < 3 {
		return signature{}, nil
	}
	if containerID < lengths.first || containerID-lengths.first >= NodeID(len(lengths.sizes)) {
		lengths.first = containerID
		sizes, err := q.TextLengthsID(q.ctx, containerID)
		if err != nil {
			return signature{}, nil
		}
		lengths.sizes = sizes
	}
	if scratch.sigIdx == nil {
		scratch.sigIdx = make(map[signature]int)
	} else {
		clear(scratch.sigIdx)
	}
	for i := range scratch.order {
		scratch.buckets[i] = scratch.buckets[i][:0]
	}
	scratch.order = scratch.order[:0]

	total := 0
	for c := containerID + 1; c < containerEnd; c = nodes[c].End {
		if q.ctx.Err() != nil {
			break
		}
		cv := nodes[c]
		if cv.Hidden || cv.Node.Type != html.ElementNode {
			continue
		}
		size := lengths.sizes[c-lengths.first]
		if size < 8 {
			continue
		}
		key := signatureOf(cv.Node, &scratch.tokens)
		idx, ok := scratch.sigIdx[key]
		if !ok {
			idx = len(scratch.order)
			scratch.sigIdx[key] = idx
			scratch.order = append(scratch.order, key)
			if idx >= len(scratch.buckets) {
				scratch.buckets = append(scratch.buckets, nil)
			}
		}
		scratch.buckets[idx] = append(scratch.buckets[idx], recordCandidate{c, cv.Node, size})
		total++
	}
	var bestKey signature
	var best []recordCandidate
	bestScore := 0
	for idx, key := range scratch.order {
		candidates := scratch.buckets[idx]
		if len(candidates) < 3 || len(candidates)*5 < 3*total {
			continue
		}
		low, high, size := -1, 0, 0
		valid := true
		for _, r := range candidates {
			childCount := 0
			rEnd := nodes[r.id].End
			for gc := r.id + 1; gc < rEnd; gc = nodes[gc].End {
				gcv := nodes[gc]
				if !gcv.Hidden && gcv.Node.Type == html.ElementNode && lengths.sizes[gc-lengths.first] > 0 {
					childCount++
				}
			}
			if low < 0 || childCount < low {
				low = childCount
			}
			high = max(high, childCount)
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
	nodes := q.Nodes
	rootID := q.rootID
	if rootID == 0 {
		rootID = q.IDs[q.root]
	}
	var lengths recordLengths
	var scratch recordScratch
	var h hash.Hash
	var bw *bufio.Writer
	seen := make(map[[sha256.Size]byte]bool)
	for i, end := rootID, nodes[rootID].End; i < end && len(out) < limit; {
		if err := q.ctx.Err(); err != nil {
			return nil, err
		}
		info := nodes[i]
		n := info.Node
		if info.Hidden || n.Type != html.ElementNode || n.Data == "table" || q.claims[n] != nil {
			i = info.End
			continue
		}
		curID := i
		i++
		switch n.Data {
		case "body", "main", "article", "section", "div", "ul", "ol":
		default:
			continue
		}
		if info.HasTable || q.containsClaim[n] || q.claims[n] != nil {
			continue
		}
		key, records := q.group(curID, &lengths, &scratch)
		if len(records) == 0 {
			continue
		}
		if h == nil {
			h = sha256.New()
			bw = bufio.NewWriter(checkedWriter{q, h})
		} else {
			h.Reset()
			bw.Reset(checkedWriter{q, h})
		}
		for _, r := range records {
			if err := q.visibleHTML(bw, r.node); err != nil {
				return nil, err
			}
		}
		if err := bw.Flush(); err != nil {
			return nil, err
		}
		var digest [sha256.Size]byte
		h.Sum(digest[:0])
		if seen[digest] {
			continue
		}
		seen[digest] = true
		container := signatureOf(n, &scratch.tokens)
		g := RecordGroup{Index: len(out), ContainerID: curID, ContainerTag: container.tag, ContainerClasses: container.class, RecordTag: key.tag, RecordClasses: key.class, RecordCount: len(records)}
		for _, s := range [...]string{container.tag, container.class, key.tag, key.class} {
			if err := q.charge("records", len(s)); err != nil {
				return nil, err
			}
		}
		for j, r := range records[:min(len(records), preview)] {
			for _, size := range [...]int{r.size, len(key.tag), len(key.class)} {
				if err := q.charge("records", size); err != nil {
					return nil, err
				}
			}
			item := Record{Index: j, NodeID: r.id, Tag: key.tag, Classes: key.class, TextLength: r.size, Text: q.TextIDBuf(q.ctx, r.id, tree.Heuristic, &q.textBuf)}
			rEnd := nodes[r.id].End
			for gc := r.id + 1; gc < rEnd; gc = nodes[gc].End {
				gcv := nodes[gc]
				if !gcv.Hidden && gcv.Node.Type == html.ElementNode {
					item.DirectChildCount++
				}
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
	return out, q.ctx.Err()
}
