package portal

import (
	"context"
	"os"
	"strings"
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
	if res.Filters.PortalTerm != "malaga" || res.TotalMatched < 10 {
		t.Errorf("term %q, %d matches", res.Filters.PortalTerm, res.TotalMatched)
	}
	for _, r := range res.Rows {
		if !strings.Contains(foldText(*r.Title), "malaga") {
			t.Errorf("row = %s", *r.Title)
		}
	}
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
