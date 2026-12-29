package portal

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

// accentServer has more agreements than one export can hold and a text search that
// distinguishes accents.
func accentServer(t *testing.T, records ...portaltest.Record) (*Client, *portaltest.Server) {
	t.Helper()
	c, srv := newTestClient(t)
	srv.AccentSensitive = true
	for i := range ExportCap + 1 {
		records = append(records, portaltest.Agreement(fmt.Sprintf("CONVENIO %d", i), "M", "E00003801", true))
	}
	srv.SetRecords(portaltest.Agreements, records...)
	return c, srv
}

func agreementsWith(word string, n int) (out []portaltest.Record) {
	for i := range n {
		out = append(out, portaltest.Agreement(fmt.Sprintf("%s %d", word, i), "M", "E00003801", true))
	}
	return out
}

// TestPortalSearchUsesEverySpelling covers a portal search that finds "león" and "leon" in
// different records. The result must have both, each record once, and two equal rows of
// different records twice.
func TestPortalSearchUsesEverySpelling(t *testing.T) {
	records := append(agreementsWith("AYUNTAMIENTO DE LEÓN", 5), agreementsWith("AYUNTAMIENTO DE LEON", 2)...)
	records = append(records, portaltest.Agreement("LEÓN (ANTES LEON)", "M", "E00003801", true), records[0])
	for _, query := range []string{"león", "LEÓN", "leo\u0301n", "leon", "Ayuntamiento León", "león leon"} {
		c, srv := accentServer(t, records...)
		res, err := c.Agreements(bg, Query{Text: query, Limit: 20})
		if err != nil {
			t.Fatalf("%q: %v", query, err)
		}
		want := 9
		if strings.HasPrefix(query, "Ayun") {
			want = 8
		}
		if query == "Ayuntamiento León" { // the longer word fits in one export too
			if res.Filters.PortalTerm != "ayuntamiento" || res.PortalTotal != 8 || res.TotalMatched != 8 || res.Truncated {
				t.Errorf("%q: %+v %+v", query, res.Filters, res.Coverage)
			}
			continue
		}
		if res.Filters.PortalTerm != "león leon" || res.PortalTotal != want || res.ExportedRows != want || res.TotalMatched != want || res.Truncated || res.BasePortalTotal != ExportCap+1+want {
			t.Errorf("%q: %+v %+v %+v", query, res.Filters, res.Coverage, res.Page)
		}
		titles := map[string]int{}
		for _, r := range res.Rows {
			titles[*r.Title]++
		}
		if len(titles) != 8 || titles["AYUNTAMIENTO DE LEÓN 0"] != 2 || titles["LEÓN (ANTES LEON)"] != 1 {
			t.Errorf("%q: titles = %v", query, titles)
		}
		if srv.Hits.Load() != 3 {
			t.Errorf("%q: %d requests", query, srv.Hits.Load())
		}
	}
}

func TestSpellingsAboveTheCapAreTruncated(t *testing.T) {
	for name, n := range map[string][2]int{"accented": {2001, 3}, "plain": {3, 2001}, "together": {1500, 600}} {
		c, _ := accentServer(t, append(agreementsWith("LEÓN", n[0]), agreementsWith("LEON", n[1])...)...)
		res, err := c.Agreements(bg, Query{Text: "león", Limit: 1})
		if err != nil || !res.Truncated || res.PortalTotal != n[0]+n[1] || res.ExportedRows != ExportCap || !codes(res.Warnings)[WarnTruncated] {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
}

// TestUnaccentedWordsAreFlagged: the accent of an arbitrary word cannot be guessed.
func TestUnaccentedWordsAreFlagged(t *testing.T) {
	const hint = "distinguishes accents"
	c, _ := accentServer(t, append(agreementsWith("CAMIÓN", 4), agreementsWith("CAMION", 1)...)...)
	for query, want := range map[string]struct {
		matched int
		hint    bool
	}{"camion": {1, true}, "camión": {5, false}, "autobus": {0, true}} {
		res, err := c.Agreements(bg, Query{Text: query, Limit: 1})
		if err != nil || res.TotalMatched != want.matched || strings.Contains(warning(res.Warnings, WarnPortalTextSearch), hint) != want.hint {
			t.Errorf("%s: %+v, %v", query, res, err)
		}
	}
}

func TestSpellings(t *testing.T) {
	for in, want := range map[string]string{
		"León": "león leon", "leon": "león leon", "leo\u0301n": "león leon", "ESPAÑA": "españa espana", "Universidad": "universidad",
		"n\u0303o\u0303 u\u0308": "ñõ no|ü u", "¿Jaén, jaen?": "jaén jaen|jaén jaen", "Col·laboració": "col·laboració collaboracio",
		"\u0301 a": "a", "": "",
	} {
		var got, folds []string
		for _, w := range queryWords(in) {
			got, folds = append(got, strings.Join(w.spellings, " ")), append(folds, w.folded)
		}
		if strings.Join(got, "|") != want || !slices.Equal(folds, foldWords(in)) {
			t.Errorf("%q = %q, folded %q", in, got, folds)
		}
	}
}

// TestLongExportsAreFlagged: the portal builds an export in chunks of 1,000 rows without a
// stable order, so a longer one can repeat a few rows in place of others.
func TestLongExportsAreFlagged(t *testing.T) {
	for n, want := range map[int]bool{1000: false, 1001: true, 2000: true, 2001: false} { // above the cap, "truncated" says so
		c, srv := newTestClient(t)
		srv.SetRecords(portaltest.Agreements, agreementsWith("CONVENIO", n)...)
		res, err := c.Agreements(bg, Query{Limit: 1})
		if err != nil || codes(res.Warnings)[WarnUnstableExport] != want || res.Truncated != (n > ExportCap) {
			t.Errorf("%d rows: %+v, %v", n, res, err)
		}
	}
}
