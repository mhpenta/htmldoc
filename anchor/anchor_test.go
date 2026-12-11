package anchor_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
	"github.com/mhpenta/htmldoc/anchor"
)

type contractCase struct {
	Name              string   `json:"name"`
	HTML              string   `json:"html"`
	RootSelector      string   `json:"rootSelector"`
	ExcludeTags       []string `json:"excludeTags"`
	ExcludeClasses    []string `json:"excludeClasses"`
	ExcludeIDs        []string `json:"excludeIDs"`
	ExcludeAttributes []string `json:"excludeAttributes"`
	Quote             string   `json:"quote"`
	Prefix            string   `json:"prefix"`
	Suffix            string   `json:"suffix"`
	Expected          string   `json:"expected"`
	Error             string   `json:"error"`
}

func (c contractCase) options() anchor.Options {
	var scope htmldoc.Scope
	if c.RootSelector != "" {
		scope = htmldoc.ScopeSelector(c.RootSelector)
	}
	return anchor.Options{
		Scope: scope,
		Visibility: htmldoc.Visibility{
			ExcludeTags:       c.ExcludeTags,
			ExcludeClasses:    c.ExcludeClasses,
			ExcludeIDs:        c.ExcludeIDs,
			ExcludeAttributes: c.ExcludeAttributes,
		},
	}
}

func TestQuoteContract(t *testing.T) {
	data, err := os.ReadFile("testdata/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []contractCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			doc, err := anchor.FromHTML(t.Context(), []byte(tc.HTML), tc.options())
			if err != nil {
				t.Fatal(err)
			}
			a, m, err := doc.Create(tc.Quote, tc.Prefix, tc.Suffix)
			if tc.Error != "" {
				if err == nil || !strings.Contains(err.Error(), tc.Error) {
					t.Fatalf("error=%v, want %s", err, tc.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if a.Quote != tc.Expected {
				t.Fatalf("quote=%q want=%q", a.Quote, tc.Expected)
			}
			if a.SourceTextHash == "" || a.Version != anchor.Version {
				t.Fatalf("invalid anchor: %+v", a)
			}
			got, err := doc.Resolve(a.Quote, a.Prefix, a.Suffix)
			if err != nil || got != m {
				t.Fatalf("stored anchor round trip=%+v %v", got, err)
			}
			// Verify match maps cleanly back to SourceMap node ranges.
			ranges, err := doc.NodeRanges(m.Start, m.End)
			if err != nil || len(ranges) == 0 {
				t.Fatalf("NodeRanges(%d, %d) = %+v, %v", m.Start, m.End, ranges, err)
			}
		})
	}
}

func TestNewFromSourceMap(t *testing.T) {
	if _, err := anchor.New(nil); !errors.Is(err, anchor.ErrInvalid) {
		t.Fatalf("New(nil) err = %v, want ErrInvalid", err)
	}
	sm, err := htmldoc.ParseSourceMap(t.Context(), []byte("<p>Revenue grew 20%.</p>"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := anchor.New(sm)
	if err != nil {
		t.Fatal(err)
	}
	a, m, err := doc.Create("Revenue grew 20%.", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if a.Quote != "Revenue grew 20%." || doc.Text[m.Start:m.End] != "Revenue grew 20%." {
		t.Fatalf("unexpected result: anchor=%+v match=%+v", a, m)
	}
}

func TestHashIgnoresDisplayChromeAndFormatting(t *testing.T) {
	opts := anchor.Options{
		Visibility: htmldoc.Visibility{ExcludeIDs: []string{"loadingDiv"}},
	}
	a, err := anchor.FromHTML(t.Context(), []byte("<p>Revenue rose.</p>"), opts)
	if err != nil {
		t.Fatal(err)
	}
	b, err := anchor.FromHTML(t.Context(), []byte("<div id='loadingDiv'>Please wait</div><p><b>Revenue</b> rose.</p>"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash() != b.Hash() {
		t.Fatal("chrome or inline markup changed content fingerprint")
	}
	c, err := anchor.FromHTML(t.Context(), []byte("<p>Revenue fell.</p>"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash() == c.Hash() {
		t.Fatal("wording change did not change fingerprint")
	}
}

func TestUnavailableRootAndQuoteLimits(t *testing.T) {
	_, err := anchor.FromHTML(t.Context(), []byte("<p>No transcript root</p>"), anchor.Options{
		Scope: htmldoc.ScopeSelector(".transcript-content"),
	})
	if !errors.Is(err, anchor.ErrInvalid) {
		t.Fatalf("missing scope err = %v, want ErrInvalid", err)
	}
	d, err := anchor.FromHTML(t.Context(), []byte("<p>Text</p>"), anchor.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(strings.Repeat("a", anchor.MaxQuoteBytes+1), "", ""); !errors.Is(err, anchor.ErrInvalid) {
		t.Fatalf("oversized quote err = %v, want ErrInvalid", err)
	}
}

func TestEmbeddedScriptNonEmpty(t *testing.T) {
	if !strings.Contains(anchor.Script, "HTMLDocQuoteAnchor") || len(anchor.ScriptBytes) != len(anchor.Script) {
		t.Fatalf("unexpected embedded script length %d/%d", len(anchor.Script), len(anchor.ScriptBytes))
	}
}

// TestJSNormalizeAndResolveParity verifies that quote_anchor.js matches Go's
// Normalize and Resolve behavior when node is installed.
func TestJSNormalizeAndResolveParity(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	data, err := os.ReadFile("testdata/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []contractCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	type jsPayload struct {
		Name       string `json:"name"`
		SourceText string `json:"sourceText"`
		Quote      string `json:"quote"`
		Prefix     string `json:"prefix"`
		Suffix     string `json:"suffix"`
		Expected   string `json:"expected"`
		Error      string `json:"error"`
		Normalized string `json:"normalized"`
	}
	payload := make([]jsPayload, 0, len(cases))
	for _, tc := range cases {
		doc, err := anchor.FromHTML(t.Context(), []byte(tc.HTML), tc.options())
		if err != nil {
			t.Fatal(err)
		}
		payload = append(payload, jsPayload{
			Name:       tc.Name,
			SourceText: doc.Text,
			Quote:      tc.Quote,
			Prefix:     tc.Prefix,
			Suffix:     tc.Suffix,
			Expected:   tc.Expected,
			Error:      tc.Error,
			Normalized: anchor.Normalize(doc.Text),
		})
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	script := `
const assert = require('node:assert/strict');
const api = require('./quote_anchor.js');
const cases = JSON.parse(process.argv[1]);
for (const tc of cases) {
	assert.equal(api.normalize(tc.sourceText), tc.normalized, tc.name + ': normalize mismatch');
	const doc = { text: tc.sourceText, parts: [{ text: tc.sourceText, start: 0 }], projection: null };
	const res = api.resolve(doc, tc.quote, tc.prefix || '', tc.suffix || '');
	assert.equal(res.status, tc.error || 'resolved', tc.name + ': status mismatch');
	if (!tc.error) {
		assert.equal(doc.text.slice(res.start, res.end), tc.expected, tc.name + ': slice mismatch');
	}
}
`
	cmd := exec.CommandContext(t.Context(), "node", "-e", script, string(rawPayload))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node parity check failed: %v\n%s", err, out)
	}
}
