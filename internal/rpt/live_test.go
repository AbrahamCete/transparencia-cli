package rpt

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Figures of the workbooks of 2026-10-01. They are only checked against that quarter.
const liveSnapshot = "2026-10-01"

// TestLive uses the Transparency Portal. Its subtests share one client, so each workbook is
// downloaded once.
func TestLive(t *testing.T) {
	if os.Getenv("TRANSPARENCIA_LIVE") != "1" {
		t.Skip("set TRANSPARENCIA_LIVE=1 to use the Transparency Portal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	c := NewClient()

	info, err := c.Info(ctx)
	if err != nil || len(info.Workbooks) != 2 || len(info.Ministries) < 25 || info.UpdateNotice == nil || codes(info.Warnings)["fallback_workbook"] {
		t.Fatalf("info = %+v, %v", info, err)
	}
	t.Logf("%s; %d ministry pages; %+v", *info.UpdateNotice, len(info.Ministries), info.Workbooks)

	national, err := c.Stats(ctx, "ministry", KindAll)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("national: %+v, PF %+v, PL %+v", national.Total, *national.ByKind.PF, *national.ByKind.PL)
	current := text(national.Sources[0].SnapshotDate) == liveSnapshot
	if current {
		if *national.ByKind.PF != (Counts{Posts: 217_540, MarkedVacant: 47_830, NotVacant: 169_710}) || *national.ByKind.PL != (Counts{Posts: 48_501, MarkedVacant: 22_128, NotVacant: 26_373}) {
			t.Errorf("national counts have changed")
		}
	} else if national.ByKind.PF.Posts < 150_000 || national.ByKind.PL.Posts < 30_000 {
		t.Errorf("implausible counts")
	}
	if len(national.Warnings) != 1 {
		t.Errorf("warnings = %+v", national.Warnings)
	}
	for _, g := range national.Groups {
		if bodyByCode(*g.Key) == nil && *g.Key != "48" {
			t.Errorf("body %s %s is not in the table", *g.Key, text(g.Name))
		}
	}

	t.Run("post", func(t *testing.T) {
		res, err := c.Post(ctx, PostQuery{Code: "5448674", Kind: KindPF})
		if err != nil {
			t.Fatal(err)
		}
		p := res.Posts[0]
		if p.Ministry.Code != "50239" || text(p.Title) != "ASESOR / ASESORA" || *p.CivilServant.Level != 30 || *p.CivilServant.SpecificSupplement < 20_000 || !res.Sources[0].Cached {
			t.Errorf("post = %+v %+v", p, p.CivilServant)
		}
	})

	// The small workbooks must give the same counts as the national ones, including the
	// bodies whose posts are spread over several files or pages.
	t.Run("ministry routing", func(t *testing.T) {
		for _, m := range []string{"MAPA", "MPJC", "Presidencia del Gobierno", "MCNU", "39", "aemet"} {
			start := time.Now()
			res, err := c.Vacancies(ctx, VacancyQuery{Ministry: m})
			if err != nil {
				t.Errorf("%s: %v", m, err)
				continue
			}
			if len(res.ByMinistry) != 1 {
				t.Errorf("%s: %+v", m, res.ByMinistry)
				continue
			}
			code := *res.ByMinistry[0].Key
			for _, g := range national.Groups {
				if *g.Key == code && g.Counts != res.Total {
					t.Errorf("%s: %+v in its workbooks, %+v in the national ones", m, res.Total, g.Counts)
				}
			}
			for _, s := range res.Sources {
				if strings.Contains(s.URL, "/total/") {
					t.Errorf("%s was read from %s", m, s.URL)
				}
			}
			t.Logf("%s: %+v from %d workbooks in %s, warnings %v", m, res.Total, len(res.Sources), time.Since(start).Round(time.Millisecond), codes(res.Warnings))
		}
	})

	// One pass over the national workbooks counts the posts of every query.
	t.Run("place names", func(t *testing.T) {
		var queries []SearchQuery
		for _, name := range []string{"Gerona", "Girona", "Lérida", "Lleida", "La Coruña", "A Coruña"} {
			queries = append(queries, SearchQuery{Query: name}, SearchQuery{Province: name})
		}
		matchers, counts := make([]*matcher, len(queries)), make([]int, len(queries))
		for i, q := range queries {
			matchers[i] = newMatcher(q)
		}
		if _, _, err := c.eachPost(ctx, KindAll, "", nil, func(r *row) error {
			for i, m := range matchers {
				if m.match(r) {
					counts[i]++
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(queries); i += 4 {
			castilian, official, province := counts[i], counts[i+2], counts[i+1]
			t.Logf("--query %s: %d posts, --query %s: %d, --province: %d", queries[i].Query, castilian, queries[i+2].Query, official, province)
			if castilian < 500 || castilian > official || official-castilian > official/50 || province < castilian {
				t.Errorf("implausible counts")
			}
		}
		res, err := c.Search(ctx, SearchQuery{Query: "Gerona", Ministry: "MINT", Limit: 1})
		if err != nil || res.Matched.Posts == 0 || !codes(res.Warnings)["place_name_in_query"] {
			t.Errorf("result = %+v, %v", res, err)
		}
	})

	t.Run("official name of a ministry", func(t *testing.T) {
		res, err := c.Vacancies(ctx, VacancyQuery{Ministry: "Ministerio para la Transición Ecológica y el Reto Demográfico"})
		if err != nil || len(res.ByMinistry) != 1 || text(res.ByMinistry[0].Key) != "50680" {
			t.Fatalf("result = %+v, %v", res, err)
		}
		t.Logf("%s: %+v", text(res.ByMinistry[0].Name), res.Total)
	})

	t.Run("keys", func(t *testing.T) {
		for code, want := range map[string]string{"NV": "NO VACANTE", "H.2": `"Estos puestos podran desarrollar`, "EX11": "EX12+EX13+EX14", "D7 1.1": "COMPLEMENTO SINGULAR DE PUESTO D7 1.1", "M1": "TITULO CLASIFICADO NIVEL 1"} {
			res, err := c.Keys(ctx, KeysQuery{Code: code})
			if err != nil || !strings.HasPrefix(res.Keys[0].Description, want) {
				t.Errorf("%s = %+v, %v", code, res, err)
			}
		}
		if res, err := c.Keys(ctx, KeysQuery{}); err != nil || len(res.Keys) < 1000 {
			t.Errorf("all keys: %v", err)
		}
	})
}
