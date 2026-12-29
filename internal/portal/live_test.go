package portal

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The live tests query the portal. Totals grow, so most checks are lower bounds taken in
// December 2026.
func newLive(t *testing.T) (*Client, context.Context) {
	if os.Getenv("TRANSPARENCIA_LIVE") != "1" {
		t.Skip("set TRANSPARENCIA_LIVE=1 to query the Portal de la Transparencia")
	}
	t.Parallel()
	ctx, cancel := context.WithTimeout(bg, 2*time.Minute)
	t.Cleanup(cancel)
	return NewClient(), ctx
}

// checkLive reports the coverage and fails on warnings that mean a changed source.
func checkLive[T any](t *testing.T, res *Result[T], err error, atLeast int, truncated bool) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: portal_total=%d exported_rows=%d truncated=%t matched=%d filters=%+v", res.Category, res.PortalTotal, res.ExportedRows, res.Truncated, res.TotalMatched, res.Filters)
	if res.PortalTotal < atLeast || res.Truncated != truncated || res.ExportedRows != min(res.PortalTotal, ExportCap) || codes(res.Warnings)[WarnTruncated] != truncated {
		t.Errorf("coverage = %+v, want at least %d records and truncated = %t; warnings %+v", res.Coverage, atLeast, truncated, res.Warnings)
	}
	for _, w := range res.Warnings {
		if w.Code == WarnRowCount || w.Code == WarnFilterMismatch {
			t.Errorf("warning %+v", w)
		}
	}
}

func TestLiveSalariesOfThePresidency(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.Salaries(ctx, Query{Ministry: "Presidencia del Gobierno", Limit: MaxLimit})
	checkLive(t, res, err, 320, false)
	found := false
	for _, r := range res.Rows {
		if r.Amount == nil || r.Position == nil || r.Year == nil {
			t.Errorf("incomplete row %+v", r)
			continue
		}
		found = found || *r.Position == "PRESIDENTE DEL GOBIERNO" && *r.Year == 2025 && *r.Amount == 95943.96
	}
	if !found {
		t.Error("the pay of 2025 of the head of government is missing")
	}
}

func TestLiveUnfilteredSalariesAreTruncatedHonestly(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.Salaries(ctx, Query{Limit: 1})
	checkLive(t, res, err, 9_185, true)
	if res.ExportedRows != ExportCap {
		t.Errorf("exported rows = %d", res.ExportedRows)
	}
}

func TestLiveSalariesOfOneYear(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.Salaries(ctx, Query{Year: 2025, Limit: MaxLimit})
	checkLive(t, res, err, 755, false)
	foreign, err := c.Salaries(ctx, Query{Ministry: "Asuntos Exteriores", Limit: 1})
	checkLive(t, foreign, err, 2_672, true)
}

func TestLiveAgreementsOfEquality(t *testing.T) {
	c, ctx := newLive(t)
	active := true
	res, err := c.Agreements(ctx, Query{Ministry: "Igualdad", Active: &active, Limit: MaxLimit})
	checkLive(t, res, err, 150, false) // agreements also expire
	all, err := c.Agreements(ctx, Query{Ministry: "Igualdad", Limit: 1})
	checkLive(t, all, err, 773, false)
}

func TestLiveAgreementSearch(t *testing.T) {
	c, ctx := newLive(t)
	active := true
	res, err := c.Agreements(ctx, Query{Active: &active, Text: "universidad málaga", Limit: MaxLimit})
	checkLive(t, res, err, 50, false)
	if res.Filters.PortalTerm != "málaga malaga" || res.TotalMatched < 10 {
		t.Errorf("term %q, %d matches", res.Filters.PortalTerm, res.TotalMatched)
	}
	for _, r := range res.Rows {
		if !strings.Contains(foldText(*r.Title), "malaga") {
			t.Errorf("row = %s", *r.Title)
		}
	}
}

// TestLiveAccentedAgreementSearch covers words that the portal's search finds only as they are
// written: in December 2026 "leon" had 79 agreements, "león" 1,039, and both together 1,091.
func TestLiveAccentedAgreementSearch(t *testing.T) {
	for word, atLeast := range map[string]int{"león": 1_039, "jaén": 203} {
		t.Run(word, func(t *testing.T) {
			c, ctx := newLive(t)
			res, err := c.Agreements(ctx, Query{Text: word, Limit: MaxLimit})
			checkLive(t, res, err, atLeast, false)
			plain, err := c.Agreements(ctx, Query{Text: foldText(word), Limit: MaxLimit})
			checkLive(t, plain, err, atLeast, false)
			if plain.TotalMatched != res.TotalMatched || plain.Filters.PortalTerm != res.Filters.PortalTerm {
				t.Errorf("%d matches without the accent, %d with it", plain.TotalMatched, res.TotalMatched)
			}
			// The joint search must have every row that the separate ones find. Exports of more
			// than exportChunk rows are unstable: two of the same search differ by up to 12 rows.
			read := func(term string) (map[string]int, int) {
				sel := selection{cat: catAgreements, term: term}
				page, _, err := c.lookup(ctx, sel)
				if err != nil {
					t.Fatal(err)
				}
				rows := map[string]int{}
				if _, _, err := c.export(ctx, sel, page.Total, func(r tableRow) error {
					rows[strings.Join(r.texts(catAgreements.columns), "|")]++
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				return rows, page.Total
			}
			joint, total := read(res.Filters.PortalTerm)
			for _, term := range strings.Fields(res.Filters.PortalTerm) {
				rows, n := read(term)
				t.Logf("%s: %d records, %d in the joint search", term, n, total)
				missing, allowed := 0, 0
				if total > exportChunk {
					allowed = 20
				}
				for row, count := range rows {
					missing += max(count-joint[row], 0)
				}
				if missing > allowed || n > total {
					t.Errorf("the joint search lacks %d rows of %q", missing, term)
				}
			}
		})
	}
}

func TestLiveOfficialNameOfTheEcologicalTransitionMinistry(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.Salaries(ctx, Query{Ministry: "Ministerio para la Transición Ecológica y el Reto Demográfico", Limit: 1})
	checkLive(t, res, err, 100, false)
}

func TestLiveRevolvingDoor(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.RevolvingDoor(ctx, Query{Limit: 1})
	checkLive(t, res, err, 644, false)
	res, err = c.RevolvingDoor(ctx, Query{Company: "telefonica", Limit: 50})
	checkLive(t, res, err, 644, false)
	if res.TotalMatched < 5 {
		t.Errorf("%d matches", res.TotalMatched)
	}
}

func TestLiveSeverance(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.Severance(ctx, Query{Limit: MaxLimit})
	checkLive(t, res, err, 93, false)
	for _, r := range res.Rows {
		if r.Name == nil || r.Monthly == nil || r.LeftOffice == nil {
			t.Errorf("incomplete row %+v", r)
		}
	}
}

func TestLiveMinistriesAndCategories(t *testing.T) {
	c, ctx := newLive(t)
	list, err := c.Ministries(ctx)
	if err != nil || len(list.Ministries) < 15 {
		t.Fatalf("ministries = %+v, %v", list, err)
	}
	res, err := c.Categories(ctx)
	if err != nil || len(res.Categories) != 4 {
		t.Fatalf("categories = %+v, %v", res, err)
	}
	for _, info := range res.Categories {
		t.Logf("%d ministries; %s: %d records", len(list.Ministries), info.PortalCategory, info.PortalTotal)
	}
}

// TestLiveSalaryQueryMatchesTheSumOfAllYears compares a search over all years with one search
// per year. The portal's own text search finds nothing for these words.
func TestLiveSalaryQueryMatchesTheSumOfAllYears(t *testing.T) {
	c, ctx := newLive(t)
	var sum atomic.Int64
	var wg sync.WaitGroup
	slots := make(chan struct{}, yearWorkers)
	for year := firstSalaryYear; year <= time.Now().Year(); year++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			res, err := c.Salaries(ctx, Query{Text: "ministro", Year: year, Limit: 1})
			if err != nil || res.Truncated {
				t.Errorf("%d: %+v, %v", year, res, err)
				return
			}
			sum.Add(int64(res.TotalMatched))
		}()
	}
	wg.Wait()
	// A new client shares nothing with the searches by year.
	res, err := NewClient().Salaries(ctx, Query{Text: "ministro", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d matches, sum of the years %d, %+v", res.TotalMatched, sum.Load(), res.Coverage)
	if int64(res.TotalMatched) != sum.Load() || res.TotalMatched < 337 || res.Truncated || res.PortalTotal < 9_185 || res.PortalTotal != res.ExportedRows {
		t.Errorf("%d matches, sum of the years %d, %+v", res.TotalMatched, sum.Load(), res.Coverage)
	}
}

func TestLiveSalaryQueryOfALargeMinistry(t *testing.T) {
	c, ctx := newLive(t)
	res, err := c.Salaries(ctx, Query{Text: "embajador", Ministry: "Asuntos Exteriores", Limit: 1})
	if err != nil || res.Truncated || res.TotalMatched < 2_130 || res.PortalTotal != res.ExportedRows {
		t.Fatalf("result = %+v, %v", res, err)
	}
	t.Logf("%d matches, %+v", res.TotalMatched, res.Coverage)
}
