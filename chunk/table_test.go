package chunk_test

import (
	"strings"
	"testing"

	"github.com/mhpenta/htmldoc"
	"github.com/mhpenta/htmldoc/chunk"
)

func tableChunks(t *testing.T, html string, target int) []chunk.Chunk {
	t.Helper()
	sm, err := htmldoc.ParseSourceMap(t.Context(), []byte(html))
	if err != nil {
		t.Fatal(err)
	}
	chunks := chunk.SourceMap(sm, chunk.Options{TargetBytes: target, BlockOnly: true})
	if rejoin(chunks) != sm.Text {
		t.Fatal("table chunks lost or duplicated content")
	}
	end := 0
	for _, c := range chunks {
		if c.Start != end || c.End <= c.Start || c.Text != sm.Text[c.Start:c.End] {
			t.Fatalf("bad range %+v at %d", c, end)
		}
		end = c.End
	}
	return chunks
}

func TestUnityTableStartsWithHeadersAndKeepsPayouts(t *testing.T) {
	// SEC export with two levels of td labels, spacer rows and no thead.
	// The old chunk boundary fell directly after Equity Acceleration.
	intro := strings.Repeat("a", 590)
	spacer := "<tr><td></td><td>&nbsp;</td></tr>"
	table := "<table>" + spacer +
		"<tr><td colspan='3'>Qualified Termination Event in Connection with a Change in Control</td></tr>" + spacer +
		"<tr><td>Name</td><td>Equity Acceleration<div>($)(5)</div></td><td>Total</td></tr>" + spacer +
		"<tr><td>Matthew Bromberg</td><td>79,587,261</td><td>81,315,665</td></tr>" +
		strings.Repeat("<tr><td>Additional executive</td><td>€1,234</td><td>€5,678</td></tr>", 18) +
		"<tr><td>Last executive</td><td>—</td><td>—</td></tr></table>"
	cs := tableChunks(t, "<p>"+intro+"</p>"+table+"<p>Notes</p>", 700)
	if len(cs) != 3 || strings.TrimSpace(cs[0].Text) != intro || strings.TrimSpace(cs[2].Text) != "Notes" {
		t.Fatalf("unexpected boundaries %+v", cs)
	}
	for _, text := range []string{"Qualified Termination", "Equity Acceleration", "Matthew Bromberg", "81,315,665", "Last executive"} {
		if !strings.Contains(cs[1].Text, text) {
			t.Errorf("missing %q in %q", text, cs[1].Text)
		}
	}
}

func TestLargeTablesStartWithHeaderAndFirstData(t *testing.T) {
	const header = "<tr><th>Group</th></tr><tr><td></td><th>Amount</th></tr>"
	const unmarked = "<tr><td>Group</td></tr><tr><td>Amount</td></tr>"
	const data = "<tr><th scope='row'>First</th><td>1,234</td></tr>"
	const more = "<tr><td>Another row</td><td>€5,678</td></tr>"
	for _, h := range []string{"<thead>" + unmarked + "</thead>", header, unmarked} {
		raw := "<table><caption>Results</caption>" + h + "<tr><td>&nbsp;</td></tr>" + data + strings.Repeat(more, 12) + "</table>"
		cs := tableChunks(t, raw, 18)
		if len(cs) < 3 || !strings.Contains(cs[0].Text, "Results\nGroup\nAmount") ||
			!strings.Contains(cs[0].Text, "First\n1,234") || strings.Contains(cs[0].Text, "Another row") {
			t.Errorf("header %q: %+v", h, cs)
		}
		for _, c := range cs[1:] {
			if !strings.Contains(c.Text, "Another row\n€5,678") {
				t.Errorf("split table row %q", c.Text)
			}
		}
	}
}

func TestTableGroupingRespectsOuterRowsAndAdjacentTables(t *testing.T) {
	row := "<tr><td>Start<table><tr><td>Nested</td></tr></table>End</td></tr>"
	table := "<table><tr><th>Header</th></tr>" + strings.Repeat(row, 6) + "</table>"
	cs := tableChunks(t, table+table, 10)
	headers := 0
	for _, c := range cs {
		if !strings.Contains(c.Text, "Start\nNested\nEnd") {
			t.Fatalf("split outer row: %q", c.Text)
		}
		if strings.Contains(c.Text, "Header") {
			headers++
		}
	}
	if headers != 2 {
		t.Fatalf("expected two independent headers, got %+v", cs)
	}
}
