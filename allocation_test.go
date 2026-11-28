package htmldoc

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestAllocationCeilings(t *testing.T) {
	cases := map[string]string{
		"huge colspan":      `<table><tr><td colspan="2147483647">x</td></tr></table>`,
		"overflow colspan":  `<table><tr><td colspan="99999999999999999999">x</td></tr></table>`,
		"huge rowspan":      `<table><tr><td rowspan="2147483647">x</td></tr></table>`,
		"span times rows":   `<table>` + strings.Repeat(`<tr><td colspan="1000" rowspan="1000">x</td></tr>`, 5000) + `</table>`,
		"padding":           `<table><tr><td colspan="1000">x</td></tr>` + strings.Repeat(`<tr></tr>`, 500000) + `</table>`,
		"repeated long":     `<table><tr><td colspan="1000">` + strings.Repeat("x", 1<<20) + `</td></tr></table>`,
		"too many columns":  `<table><tr>` + strings.Repeat(`<td>x</td>`, 100000) + `</tr></table>`,
		"rowspan per cells": `<table>` + strings.Repeat(`<tr></tr>`, 100000) + `<tr>` + strings.Repeat(`<td rowspan="100000">x</td>`, 1000) + `</tr></table>`,
	}

	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			p := page(t, raw, Limits{})
			_, err := p.Extract(t.Context(), Request{Tables: &TableOptions{KeepSingleRow: true}})
			runtime.ReadMemStats(&after)
			if err != nil && !errors.Is(err, ErrTableTooLarge) {
				t.Fatal(err)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 400<<20+uint64(len(raw))*40 {
				t.Fatalf("allocated %d bytes", n)
			}
		})
	}
}
func TestOrdinaryDocumentFitsTheBudget(t *testing.T) {
	var table strings.Builder
	table.WriteString(`<table>`)
	for range 60 {
		table.WriteString(`<tr><td colspan="3">Revenue from operations</td><td>$</td><td>1,234</td><td colspan="2">5,678</td></tr>`)
	}
	table.WriteString(`</table>`)
	r, err := page(t, strings.Repeat(table.String(), 400), Limits{}).Extract(t.Context(), both())
	tables := r.Tables
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 400 {
		t.Fatalf("got %d tables", len(tables))
	}
}
