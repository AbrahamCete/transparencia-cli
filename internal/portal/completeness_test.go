package portal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

// in2026 fixes the last year of a search that is split by year.
func in2026() time.Time { return time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC) }

func warning(ws []Warning, code string) string {
	i := slices.IndexFunc(ws, func(w Warning) bool { return w.Code == code })
	if i < 0 {
		return ""
	}
	return ws[i].Message
}

// TestSalaryQueryCoversEveryYear covers a portal search that does not index the published
// columns: its zero hits must not become an empty and complete result.
func TestSalaryQueryCoversEveryYear(t *testing.T) {
	srv := portaltest.New(t)
	c := NewClient(WithBaseURL(srv.URL), WithNowFunc(in2026))
	for name, tt := range map[string]struct {
		q              Query
		total, matched int
	}{
		"all ministries": {Query{Text: "embajador", Limit: 1}, portaltest.SalaryTotal, portaltest.ForeignSalaryTotal},
		"one ministry":   {Query{Ministry: "exteriores", Text: "embajador", Limit: 1}, portaltest.ForeignSalaryTotal, portaltest.ForeignSalaryTotal},
		"rare word":      {Query{Text: "ministra", Limit: 1}, portaltest.SalaryTotal, 1},
		"no match":       {Query{Text: "zzzqqq", Limit: 1}, portaltest.SalaryTotal, 0},
	} {
		res, err := c.Salaries(bg, tt.q)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.Truncated || res.TotalMatched != tt.matched || res.PortalTotal != tt.total || res.BasePortalTotal != tt.total || res.ExportedRows != tt.total || res.Filters.PortalTerm != "" || res.Filters.Year != nil {
			t.Errorf("%s: %+v %+v %+v", name, res.Coverage, res.Page, res.Filters)
		}
		if got := codes(res.Warnings); got[WarnTruncated] || got[WarnPortalTextSearch] || got[WarnRowCount] || got[WarnFilterMismatch] {
			t.Errorf("%s: warnings = %+v", name, res.Warnings)
		}
	}
	// The years stay in the cache, so another word needs no requests.
	before := srv.Hits.Load()
	if _, err := c.Salaries(bg, Query{Text: "policia", Limit: 1}); err != nil || srv.Hits.Load() != before {
		t.Errorf("%d new requests, %v", srv.Hits.Load()-before, err)
	}
}

func TestIncompleteYearSplitIsTruncated(t *testing.T) {
	many := func(n, year int) (out []portaltest.Record) {
		for i := range n {
			out = append(out, portaltest.Salary(fmt.Sprintf("Ministro %d", i), "M", "E00003801", 1, year))
		}
		return out
	}
	for name, tt := range map[string]struct {
		records         []portaltest.Record
		total, exported int
	}{
		"a year above the cap":         {append(many(2100, 2025), many(5, 2024)...), 2105, 2005},
		"records outside of the years": {append(many(1500, 2025), many(600, 2011)...), 2100, 1500},
	} {
		t.Run(name, func(t *testing.T) {
			srv := portaltest.New(t)
			srv.SetRecords(portaltest.Salaries, tt.records...)
			res, err := NewClient(WithBaseURL(srv.URL), WithNowFunc(in2026)).Salaries(bg, Query{Text: "ministro", Limit: 1})
			if err != nil || !res.Truncated || res.PortalTotal != tt.total || res.ExportedRows != tt.exported || res.TotalMatched != tt.exported || !codes(res.Warnings)[WarnTruncated] {
				t.Errorf("result = %+v, %v", res, err)
			}
		})
	}
}

func TestYearSplitHonoursTheDeadline(t *testing.T) {
	srv := portaltest.New(t)
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	srv.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if srv.Hits.Load() >= 6 {
			cancel()
			<-r.Context().Done()
			return true
		}
		return false
	}
	res, err := NewClient(WithBaseURL(srv.URL), WithNowFunc(in2026)).Salaries(ctx, Query{Text: "embajador", Limit: 1})
	if res != nil || !errors.Is(err, context.Canceled) || srv.Hits.Load() > 6+yearWorkers {
		t.Errorf("result = %+v, %v after %d requests", res, err, srv.Hits.Load())
	}
}

// TestZeroPortalHitsAreNoProofOfAbsence uses a server whose agreement search ignores the
// published columns.
func TestZeroPortalHitsAreNoProofOfAbsence(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Unindexed = map[string]bool{portaltest.Agreements: true}
	res, err := c.Agreements(bg, Query{Active: ptr(true), Text: "extremadura", Limit: 5})
	base := portaltest.InteriorActiveTotal + portaltest.EqualityActiveTotal
	if err != nil || !res.Truncated || res.PortalTotal != base || res.BasePortalTotal != base || res.ExportedRows != ExportCap || res.TotalMatched != 1 || res.Filters.PortalTerm != "" {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if got := warning(res.Warnings, WarnPortalTextSearch); !strings.Contains(got, "not proof") || !codes(res.Warnings)[WarnTruncated] {
		t.Errorf("warnings = %+v", res.Warnings)
	}
}

// TestUnindexedCategoriesAreNeverPreselected: hidden text gives the portal some hits, which
// are not a superset of the matching rows.
func TestUnindexedCategoriesAreNeverPreselected(t *testing.T) {
	c, srv := newTestClient(t)
	var records []portaltest.Record
	for i := range 2100 {
		r := portaltest.Record{Cells: []any{fmt.Sprint("N", i), "Director", "M", "01/02/2020", "X", "01/03/2020"}}
		if i < 3 {
			r.Cells[1], r.Hidden = "Asesor", "director"
		}
		records = append(records, r)
	}
	srv.SetRecords(portaltest.Authorisations, records...)
	res, err := c.RevolvingDoor(bg, Query{Text: "director", Limit: 1})
	if err != nil || !res.Truncated || res.PortalTotal != 2100 || res.TotalMatched != 1997 || res.Filters.PortalTerm != "" || srv.Hits.Load() != 2 {
		t.Errorf("result = %+v, %v after %d requests", res, err, srv.Hits.Load())
	}
}

// TestPagingSurvivesAnUnstableOrder reads every page with a new client, like separate
// commands do, from a server that returns the rows in another order each time.
func TestPagingSurvivesAnUnstableOrder(t *testing.T) {
	srv := portaltest.New(t)
	srv.Shuffle = true
	var agreements, salaries, doors, payments []portaltest.Record
	for i := range 60 {
		n := strconv.Itoa(i / 2) // every row has a twin that differs in one column at most
		agreements = append(agreements, portaltest.Agreement("Convenio "+n, "M", "E00003801", i%4 < 2))
		salaries = append(salaries, portaltest.Salary("Director", "M", "E00003801", i, 2024+i%2))
		doors = append(doors, portaltest.Record{Cells: []any{"N" + n, "P", "M", "01/02/2020", "X" + strconv.Itoa(i%2), "01/03/2020"}})
		payments = append(payments, portaltest.Record{Cells: []any{"N", "M", "P", "13/07/2021", nil, nil, i % 7, i}})
	}
	srv.SetRecords(portaltest.Agreements, agreements...)
	srv.SetRecords(portaltest.Salaries, salaries...)
	srv.SetRecords(portaltest.Authorisations, doors...)
	srv.SetRecords(portaltest.Severance, payments...)
	checkPaging(t, srv, (*Client).Agreements)
	checkPaging(t, srv, (*Client).Salaries)
	checkPaging(t, srv, (*Client).RevolvingDoor)
	checkPaging(t, srv, (*Client).Severance)
}

func checkPaging[T any](t *testing.T, srv *portaltest.Server, get func(*Client, context.Context, Query) (*Result[T], error)) {
	t.Helper()
	read := func(limit, offset int) *Result[T] {
		res, err := get(NewClient(WithBaseURL(srv.URL)), bg, Query{Limit: limit, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	dump := func(rows []T) (out []string) {
		for _, r := range rows {
			out = append(out, dumpJSON(t, r))
		}
		return out
	}
	all := read(MaxLimit, 0)
	var paged []T
	for next := ptr(0); next != nil; {
		page := read(7, *next)
		paged = append(paged, page.Rows...)
		next = page.NextOffset
	}
	if want := dump(all.Rows); len(want) != 60 || !slices.Equal(dump(paged), want) {
		t.Errorf("%s: the pages differ from the whole result", all.Category)
	}
}

func TestTruncatedWarningMentionsTheUnstableSample(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Agreements(bg, Query{Limit: 1})
	if err != nil || !strings.Contains(warning(res.Warnings, WarnTruncated), "may vary between requests") {
		t.Errorf("result = %+v, %v", res, err)
	}
}

func TestAnomalousExportsAreNotCached(t *testing.T) {
	head := portaltest.Headers[portaltest.Severance]
	row := severanceRows[1]
	for name, tt := range map[string]struct {
		body []byte
		fail bool
	}{
		"wrong row count":  {portaltest.Export(head, row), false},
		"too many rows":    {portaltest.Export(head, row, row, row), false},
		"no header":        {portaltest.Export(row, row), true},
		"malformed string": {portaltest.Export(head, row, []any{portaltest.RawCell{Type: "s", XML: "<v>999</v>"}}), true},
	} {
		t.Run(name, func(t *testing.T) {
			c, srv := newTestClient(t)
			srv.SetExport(portaltest.Severance, tt.body)
			res, err := c.Severance(bg, Query{Limit: 5})
			if (err != nil) != tt.fail || !tt.fail && !codes(res.Warnings)[WarnRowCount] {
				t.Fatalf("result = %+v, %v", res, err)
			}
			srv.SetExport(portaltest.Severance, nil)
			res, err = c.Severance(bg, Query{Limit: 5})
			if err != nil || res.ExportedRows != portaltest.SeveranceTotal || len(res.Warnings) != 0 || res.Sources[1].Cached {
				t.Fatalf("the bad export was cached: %+v, %v", res, err)
			}
			if res, err = c.Severance(bg, Query{Limit: 5}); err != nil || !res.Sources[1].Cached || srv.Hits.Load() != 3 {
				t.Errorf("a good export must be cached: %+v, %v", res, err)
			}
		})
	}
}
