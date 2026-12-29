package rpt

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

func TestApprovedRoutes(t *testing.T) {
	for _, p := range []string{
		LandingPath, rpttest.MapaPage, rpttest.NationalPF, rpttest.NationalPL, rpttest.MapaPL, rpttest.TaxAgencyPF, rpttest.AccentPF,
		strings.ReplaceAll(rpttest.AccentPF, "%C3", "%c3"),
		workbookDir + "pg/261001-RPT-PJR-52286-AP-PL.xlsx", workbookDir + "aepd/261001-RPT-X22X02-1451-PF.xlsx",
	} {
		if u, err := url.Parse(DefaultBaseURL + p); err != nil || !approvedRoute(u) {
			t.Errorf("%s refused (%v)", p, err)
		}
	}
	for _, p := range []string{
		"/", LandingPath + "/", LandingPath + "/historico", LandingPath + "/rpt-mapa/x", LandingPath + "/rpt-..", LandingPath + "?x=1", LandingPath + "?",
		rpttest.NationalPF + "?x=1", rpttest.NationalPF + ".html", strings.Replace(rpttest.NationalPF, "261001", "261399", 1),
		strings.Replace(rpttest.MapaPF, "/mapa/", "/%2E%2E/", 1), strings.Replace(rpttest.MapaPF, "/mapa/", "/a%2Fb/", 1), strings.Replace(rpttest.MapaPF, "/mapa/", "/a%00/", 1),
		strings.Replace(rpttest.MapaPF, "/mapa/", "/total/", 1), strings.Replace(rpttest.MapaPF, "50244", "APA", 1),
		strings.Replace(rpttest.MapaPF, "actual", "historico", 1), workbookDir + "msnd/ingesa/Plantilla%20CND_23-11-26.xlsx",
	} {
		if u, err := url.Parse(DefaultBaseURL + p); err == nil && approvedRoute(u) {
			t.Errorf("%s approved", p)
		}
	}
}

func TestNationalDiscoveryAndFallback(t *testing.T) {
	c, _ := newTestClient(t)
	got, warnings, err := c.nationalEditions(ctx, kindsOf(""))
	if err != nil || len(warnings) != 0 || len(got) != 2 || got[0].path != rpttest.NationalPF || got[1].path != rpttest.NationalPL || got[0].date != "2026-10-01" {
		t.Fatalf("editions = %+v, %v, %v", got, warnings, err)
	}

	// A newer quarter replaces the older one, whatever the order of the links.
	c, srv := newTestClient(t)
	next := strings.Replace(rpttest.NationalPF, "261001", "270101", 1)
	srv.SetBody(LandingPath, []byte(`<html><a href="`+next+`">a</a>`+rpttest.Landing()))
	if got, _, err := c.nationalEditions(ctx, []string{KindPF}); err != nil || got[0].path != next || got[0].date != "2027-01-01" {
		t.Errorf("editions = %+v, %v", got, err)
	}

	for name, body := range map[string][]byte{"page without links": []byte("<html></html>"), "page is gone": nil} {
		c, srv := newTestClient(t)
		srv.SetBody(LandingPath, body)
		res, err := c.Post(ctx, PostQuery{Code: "5448674"})
		if err != nil || !codes(res.Warnings)["fallback_workbook"] {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
	for _, status := range []int{403, 429, 500} {
		c, srv := newTestClient(t)
		srv.Before = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(status); return true }
		if _, err := c.Post(ctx, PostQuery{Code: "5448674"}); err == nil || srv.Hits.Load() != 1 {
			t.Errorf("HTTP %d: err = %v, hits = %d", status, err, srv.Hits.Load())
		}
	}
}

func TestMinistryRoutingAvoidsNationalWorkbooks(t *testing.T) {
	for ministry, want := range map[string]struct {
		posts int
		files []string
	}{
		"MAPA":                     {4, []string{rpttest.MapaPF, rpttest.MapaPL}},
		"50244":                    {4, []string{rpttest.MapaPF, rpttest.MapaPL}},
		"agricultura":              {4, []string{rpttest.MapaPF, rpttest.MapaPL}},
		"mhac":                     {1, []string{rpttest.HaciendaPF}},
		"AEAT":                     {2, []string{rpttest.TaxAgencyPF, rpttest.TaxAgencyPL}},
		"presidencia, justicia":    {2, []string{rpttest.JusticePF, rpttest.PresidencyPF}}, // two portal pages
		"Presidencia del Gobierno": {1, []string{rpttest.PresidencyPF}},
		"espacio":                  {1, []string{rpttest.SpacePF}}, // only known from the landing page
	} {
		t.Run(ministry, func(t *testing.T) {
			c, srv := newTestClient(t)
			res, err := c.Vacancies(ctx, VacancyQuery{Ministry: ministry})
			if err != nil || res.Total.Posts != want.posts || len(res.ByMinistry) != 1 {
				t.Fatalf("result = %+v, %v", res, err)
			}
			var files []string
			for _, p := range srv.Paths() {
				if strings.HasSuffix(p, ".xlsx") {
					files = append(files, p)
				}
			}
			if !slices.Equal(files, want.files) {
				t.Errorf("downloaded %v, want %v", files, want.files)
			}
			for _, s := range res.Sources {
				if text(s.SnapshotDate) != "2026-10-01" {
					t.Errorf("source = %+v", s)
				}
			}
		})
	}
}

func TestMinistryWarnings(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Vacancies(ctx, VacancyQuery{Ministry: "hacienda"})
	if err != nil || !codes(res.Warnings)["attached_bodies_excluded"] || !codes(res.Warnings)["no_workbook"] || res.ByKind.PL != nil {
		t.Errorf("result = %+v, %v", res, err)
	}
	if res, err = c.Vacancies(ctx, VacancyQuery{Ministry: "mesp"}); err != nil || !codes(res.Warnings)["unlisted_ministry"] {
		t.Errorf("result = %+v, %v", res, err)
	}
}

// A body whose page or workbook has moved is read from the national workbooks.
func TestMovedMinistryFallsBackToNational(t *testing.T) {
	for name, body := range map[string][]byte{"page is gone": nil, "no workbook": []byte(rpttest.MinistryPage())} {
		c, srv := newTestClient(t)
		srv.SetBody(rpttest.MapaPage, body)
		res, err := c.Vacancies(ctx, VacancyQuery{Ministry: "MAPA"})
		if err != nil || res.Total.Posts != 4 || !codes(res.Warnings)["ministry_page_changed"] {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
	c, srv := newTestClient(t)
	srv.SetBody(rpttest.MapaPage, nil)
	srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, rpttest.KeysPF()))
	srv.SetBody(rpttest.NationalPL, rpttest.National(rpttest.HeaderPL, rpttest.KeysPL()))
	var missing *NotFoundError
	if _, err := c.Vacancies(ctx, VacancyQuery{Ministry: "MAPA"}); !errors.As(err, &missing) {
		t.Errorf("err = %v", err)
	}
	if _, err := c.Vacancies(ctx, VacancyQuery{Ministry: "77777"}); !errors.As(err, &missing) {
		t.Errorf("unknown code: %v", err)
	}
	if _, err := c.Vacancies(ctx, VacancyQuery{Ministry: "atlantis"}); !errors.As(err, &missing) {
		t.Errorf("unknown name: %v", err)
	}
}

func TestFindBody(t *testing.T) {
	for in, want := range map[string]string{
		"hacienda": "52500", "Ministerio de Hacienda": "52500", "MITECO": "50680", "transición ecológica": "50680", "igualdad": "50716",
		"csic": "47811", "meteorologia": "48150", "Reina Sofía": "1238", "interior": "38", "casa real": "32", "defensa": "33", "justicia": "52286",
	} {
		if b, err := findBody(in); err != nil || b == nil || b.code != want {
			t.Errorf("%s = %+v, %v; want %s", in, b, err, want)
		}
	}
	var bad *ValidationError
	for _, in := range []string{"agencia", "social", "autoridad independiente"} {
		if b, err := findBody(in); !errors.As(err, &bad) {
			t.Errorf("%s = %+v, %v; want an ambiguity error", in, b, err)
		}
	}
	seen := map[string]bool{}
	for _, b := range bodies {
		for _, key := range append([]string{b.code}, b.aliases...) {
			if seen[key] {
				t.Errorf("%s is repeated", key)
			}
			seen[key] = true
		}
		for _, page := range b.pages {
			if !ministryPageRoute.MatchString(LandingPath + "/rpt-" + page) {
				t.Errorf("%s has a bad page %s", b.code, page)
			}
		}
	}
}
