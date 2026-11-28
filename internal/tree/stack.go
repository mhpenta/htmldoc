package tree

import "slices"

// openTags tracks source frames, including wrappers omitted from the rewrite.
type frame struct {
	name               string
	previous           int // one-based index of the preceding frame with the same name
	serial             uint64
	dropped, protected bool
}
type openTags struct {
	frames []frame
	latest map[string]int
	serial uint64
	// lowest stack length since a formatting element of each name was closed
	// implicitly; the parser may have reconstructed it anywhere above that.
	reconstructFrom map[string]int
}

func (s *openTags) push(f frame) {
	if s.latest == nil {
		s.latest = make(map[string]int)
	}
	f.previous = s.latest[f.name]
	if f.serial == 0 {
		s.serial++
		f.serial = s.serial
	}
	s.frames = append(s.frames, f)
	s.latest[f.name] = len(s.frames)
}
func (s *openTags) popFrom(i int) {
	for j := len(s.frames) - 1; j >= i; j-- {
		f := s.frames[j]
		if f.previous == 0 {
			delete(s.latest, f.name)
		} else {
			s.latest[f.name] = f.previous
		}
	}
	s.frames = s.frames[:i]
	for name, low := range s.reconstructFrom {
		if i < low {
			s.reconstructFrom[name] = i
		}
	}
}

// adopt applies the adoption agency algorithm's stack changes: the formatting
// element at i is replaced by a clone just above the furthest block at fb.
// Frames between them stay open only when they are formatting elements (as
// clones); the furthest block and everything above it stay open.
// It returns the clone's index.
func (s *openTags) adopt(i, fb int) int {
	clone := s.frames[i]
	clone.serial = 0
	rest := append([]frame(nil), s.frames[i+1:]...)
	s.popFrom(i)
	at := 0
	for j, f := range rest {
		if j >= fb-i-1 || formatting[f.name] {
			s.push(f)
		}
		if j == fb-i-1 {
			s.push(clone)
			at = len(s.frames) - 1
		}
	}
	return at
}

var paragraphBreaks = words("address article aside blockquote center dd details dialog dir div dl dt fieldset figcaption figure footer h1 h2 h3 h4 h5 h6 header hgroup hr li listing main menu nav ol p pre search section summary ul")
var headContent = words("base basefont bgsound link meta noframes noscript script style template title")
var paragraphParents = words("address article aside blockquote body button center dd details dialog dir div dl dt fieldset figcaption figure footer form header hgroup li main menu nav ol search section summary td th ul")

// Only infer a close for an open optional element at the top of the stack.
// Explicit and ambiguous intervening boundaries still go through the usual
// matching checks. The HTML rules for these tags do not apply in foreign content.
func (s *openTags) impliedStart(name string) int {
	i := len(s.frames)
	if s.latest["svg"] != 0 || s.latest["math"] != 0 {
		return i
	}
	if name == "li" || name == "dd" || name == "dt" {
		if j := s.openItem(name, false); j >= 0 {
			i = j
		}
	}
	// These start tags close a p element in button scope, wherever it is.
	i = min(i, s.pClose(name))
	for i > 0 {
		switch s.frames[i-1].name {
		case "head":
			if headContent[name] {
				return i
			}
		case "h1", "h2", "h3", "h4", "h5", "h6":
			// A heading start tag closes a heading that is the current node.
			if !headings[name] || i != len(s.frames) && s.frames[i].name != "p" {
				return i
			}
		case "p":
			if !paragraphBreaks[name] {
				return i
			}
		case "li":
			if name != "li" {
				return i
			}
		case "dt", "dd":
			if name != "dt" && name != "dd" {
				return i
			}
		case "option":
			if name != "option" && name != "optgroup" {
				return i
			}
		case "optgroup":
			if name != "optgroup" {
				return i
			}
		default:
			return i
		}
		i--
	}
	return i
}

// Do not infer a close across an intervening non-optional element. The end
// tag might be outside HTML scope (for example across a table cell).
func (s *openTags) impliedEnd(parent int) int {
	i := len(s.frames)
	if s.latest["svg"] != 0 || s.latest["math"] != 0 {
		return i
	}
	name := s.frames[parent].name
	for i > parent+1 {
		switch s.frames[i-1].name {
		case "p":
			if !paragraphParents[name] {
				return len(s.frames)
			}
		case "li":
			if name != "ul" && name != "ol" && name != "menu" {
				return len(s.frames)
			}
		case "dt", "dd":
			if name != "dl" {
				return len(s.frames)
			}
		case "option":
			if name != "optgroup" && name != "select" && name != "datalist" {
				return len(s.frames)
			}
		case "optgroup":
			if name != "select" {
				return len(s.frames)
			}
		default:
			return len(s.frames)
		}
		i--
	}
	return i
}

// The HTML parser's end tag handling is scoped. These sets mirror the HTML
// standard's tree construction rules closely enough for the lexical stack to
// track which source frames an end tag actually closes.
var (
	formatting   = words("a b big code em font i nobr s small strike strong tt u")
	special      = words("address applet area article aside base basefont bgsound blockquote body br button caption center col colgroup dd details dir div dl dt embed fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hgroup hr html iframe img input keygen li link listing main marquee menu meta nav noembed noframes noscript object ol p param plaintext pre script search section select source style summary table tbody td template textarea tfoot th thead title tr track ul wbr xmp mi mo mn ms mtext annotation-xml foreignobject desc")
	defaultScope = words("applet caption html marquee object table td template th mi mo mn ms mtext annotation-xml foreignobject desc")
	tableParts   = words("caption table tbody td tfoot th thead tr")
	tableScope   = words("html table template")
	selectParts  = words("optgroup option select")
)

// endIgnored reports whether the HTML parser ignores an end tag named name
// when the source frames above the matching frame are still open.
func endIgnored(name string, above []frame) bool {
	for _, f := range above {
		switch {
		case f.name == "select" && !selectParts[name]:
			return true
		case tableParts[name]:
			if tableScope[f.name] {
				return true
			}
		case special[name] || formatting[name]:
			if defaultScope[f.name] || name == "li" && (f.name == "ol" || f.name == "ul") || name == "p" && f.name == "button" {
				return true
			}
		default:
			// "Any other end tag" stops at the first special element.
			if special[f.name] {
				return true
			}
		}
	}
	return false
}

// orphan is a formatting element that an ancestor's end tag closed implicitly.
// Its own end tag may still follow while that ancestor's parent is open; it
// must not be matched against an unrelated outer element of the same name.
type orphan struct {
	parent  int    // stack index of the parent, or -1
	serial  uint64 // serial of that parent frame
	dropped bool
}
type orphans struct {
	open map[string][]orphan
	// Formatting elements the parser may still reconstruct. They stay in its
	// list of active formatting elements until their own end tag, or until the
	// innermost marker element (a table cell, for example) open when they
	// were closed is itself closed. Each entry's parent is that marker.
	pending []pendingFormat
}
type pendingFormat struct {
	name string
	orphan
}

func (o *orphans) add(s *openTags, at int, f frame) {
	if o.open == nil {
		o.open = make(map[string][]orphan)
	}
	if s.reconstructFrom == nil {
		s.reconstructFrom = make(map[string]int)
	}
	e := orphan{parent: at - 1, dropped: f.dropped}
	if at > 0 {
		e.serial = s.frames[at-1].serial
	}
	o.open[f.name] = append(o.open[f.name], e)
	m := orphan{parent: -1}
	for name := range markers {
		if j := s.latest[name] - 1; j >= 0 && j < at && j > m.parent {
			m.parent, m.serial = j, s.frames[j].serial
		}
	}
	o.pending = append(o.pending, pendingFormat{f.name, m})
	if p, ok := s.reconstructFrom[f.name]; !ok || at < p {
		s.reconstructFrom[f.name] = at
	}
}

// reconstructed reports whether an end tag named name may close an element
// the parser reconstructed, and the frames above which it could be.
func (o *orphans) reconstructed(s *openTags, name string) ([]frame, bool) {
	p, ok := s.reconstructFrom[name]
	if !ok {
		return nil, false
	}
	delete(s.reconstructFrom, name)
	return s.frames[min(p, len(s.frames)):], true
}

// reconstructionDiverges reports whether the adoption agency algorithm could
// treat hidden elements in region differently once dropped frames are gone:
// region holds a hidden element, a dropped frame and a candidate furthest block.
// dropped reports that the formatting element itself was dropped, so the
// flattened document has no element to run the algorithm on.
func reconstructionDiverges(region []frame, dropped bool) bool {
	var hidden, block bool
	for _, f := range region {
		hidden = hidden || !f.dropped && f.protected
		dropped = dropped || f.dropped
		block = block || special[f.name]
	}
	return hidden && dropped && block
}

// take consumes the newest orphan named name that is still in scope and is
// nested more deeply than the newest open frame with the same name.
func (o *orphans) take(s *openTags, name string) (orphan, bool) {
	list := o.open[name]
	match := s.latest[name] - 1
	for len(list) > 0 {
		e := list[len(list)-1]
		if !e.valid(s) {
			list = list[:len(list)-1]
			continue
		}
		if e.parent < match {
			break
		}
		o.open[name] = list[:len(list)-1]
		return e, true
	}
	if o.open != nil {
		o.open[name] = list
	}
	return orphan{}, false
}

// furthestBlock returns the first special frame above the formatting element
// at i, or zero when there is none.
func furthestBlock(frames []frame, i int) int {
	for j := i + 1; j < len(frames); j++ {
		if special[frames[j].name] {
			return j
		}
	}
	return 0
}

// adoptionDiverges reports whether one adoption agency pass leaves different
// elements open once dropped frames are gone. span runs from the formatting
// element to the furthest block, inclusive. With the formatting element
// dropped, a kept element in between stays open in the flattened document but
// is closed in the source.
func adoptionDiverges(span []frame) bool {
	if !span[0].dropped {
		return false
	}
	for _, f := range span[1 : len(span)-1] {
		if !f.dropped && !formatting[f.name] {
			return true
		}
	}
	return false
}

var headings = words("h1 h2 h3 h4 h5 h6")

// startDiverges reports whether a start tag closes an element in only one of
// the source and the flattened document, because dropped frames change which
// element is current. The HTML parser closes a heading only when it is the
// current node, and an open li, dd or dt only when no special element other
// than address, div or p is nested inside it. reconstructs reports that the
// parser may have reconstructed a formatting element, which would then be the
// current node. Even when the element closed is not hidden, the stacks
// then disagree and later end tags can move a hidden boundary.
func (s *openTags) startDiverges(name string, reconstructs bool) bool {
	switch {
	case headings[name]:
		top := s.pClose(name) - 1
		for j := top; j >= 0; j-- {
			if f := s.frames[j]; !f.dropped {
				return headings[f.name] && (j != top || reconstructs)
			}
		}
	case name == "li" || name == "dd" || name == "dt":
		return s.openItem(name, false) != s.openItem(name, true)
	}
	return false
}

// pClose returns the stack length after a start tag closes a p element in
// button scope.
func (s *openTags) pClose(name string) int {
	j := s.latest["p"] - 1
	if j < 0 || !paragraphBreaks[name] {
		return len(s.frames)
	}
	for _, f := range s.frames[j+1:] {
		if defaultScope[f.name] || f.name == "button" {
			return len(s.frames)
		}
	}
	return j
}

// openItem returns the index of the li (or dd/dt) that a new item start tag
// closes, or -1. The search stops at a special element other than address,
// div or p. keptOnly ignores frames the flattener dropped.
func (s *openTags) openItem(name string, keptOnly bool) int {
	for j := len(s.frames) - 1; j >= 0; j-- {
		f := s.frames[j]
		if keptOnly && f.dropped {
			continue
		}
		if f.name == name || name != "li" && (f.name == "dd" || f.name == "dt") {
			return j
		}
		if special[f.name] && f.name != "address" && f.name != "div" && f.name != "p" {
			return -1
		}
	}
	return -1
}

var markers = words("applet caption marquee object td template th")

// clearsFormatting reports whether closing these frames clears the list of
// formatting elements the parser would otherwise reconstruct.
func clearsFormatting(frames []frame) bool {
	for _, f := range frames {
		if markers[f.name] {
			return true
		}
	}
	return false
}

func (e orphan) valid(s *openTags) bool {
	return e.parent < 0 || e.parent < len(s.frames) && s.frames[e.parent].serial == e.serial
}

// reconstructs reports whether a formatting element closed implicitly may
// still be reconstructed in the source. The current node is then uncertain:
// for a dropped element the flattened document never reconstructs it, and for
// a kept one the lexical stack does not track where the parser put it.
func (o *orphans) reconstructs(s *openTags) bool {
	for len(o.pending) > 0 {
		if o.pending[len(o.pending)-1].valid(s) {
			return true
		}
		o.pending = o.pending[:len(o.pending)-1]
	}
	return false
}

// closed records that an end tag closed the formatting element named name,
// removing it from the elements the parser may reconstruct.
func (o *orphans) closed(name string) {
	for j := len(o.pending) - 1; j >= 0; j-- {
		if o.pending[j].name == name {
			o.pending = slices.Delete(o.pending, j, j+1)
			return
		}
	}
}

// hiddenFormatting reports whether frames include a kept, hidden formatting
// element. The adoption agency algorithm clones such elements, and the
// parser's limit of three identical entries decides which ones it still
// tracks. The lexical stack does not model that list, so misnesting that
// involves one is rejected.
func hiddenFormatting(frames []frame) bool {
	for _, f := range frames {
		if !f.dropped && f.protected && formatting[f.name] {
			return true
		}
	}
	return false
}
