package rpt

import (
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

// TestPlaceNamesInAQuery uses the published spellings of units and localities.
func TestPlaceNamesInAQuery(t *testing.T) {
	c, srv := newTestClient(t)
	row := func(province, code, title, locality string) []any {
		r := rpttest.PF("52500", province, code, title, "18", 1, "A1", "NV")
		r[11] = locality
		return r
	}
	srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, rpttest.KeysPF(),
		row("17", "1", "GESTOR", "GIRONA"),
		row("25", "2", "GESTOR", "LLEIDA"),
		row("15", "3", "GESTOR", "CORUÑA, A"),
		row("15", "4", "GESTOR", "FERROL"),
		row("20", "5", "GESTOR", "DONOSTIA-SAN SEBASTIAN"),
		row("20", "6", "GESTOR EN SAN SEBASTIAN", "IRUN"),
		row("28", "7", "GESTOR", "SAN SEBASTIAN DE LOS REYES"),
		row("28", "8", "CONSERVADOR DEL FONDO GERONA", "MADRID"),
		row("28", "9", "TRADUCTOR DE GIRONA", "MADRID")))
	for _, tt := range []struct {
		query, province, want string
		hint                  string
	}{
		{"Gerona", "", "1 8", "--province Girona"},
		{"girona", "", "1 9", "--province Girona"},
		{"gestor Gerona", "", "1", "--province Girona"},
		{"Lérida", "", "2", "--province Lleida"},
		{"La Coruña", "", "3", `--province "A Coruña"`},
		{"A Coruña", "", "3", `--province "A Coruña"`},
		{"Donostia", "", "5 6", "--province Gipuzkoa"},
		{"San Sebastián", "", "5 6 7", "--province Gipuzkoa"},
		{"San Sebastián de los Reyes", "", "7", ""}, // another town
		{"Gerona", "17", "1", ""},
		{"gestor", "", "1 2 3 4 5 6 7", ""},
		{"Gero", "", "8", ""},
	} {
		res, err := c.Search(ctx, SearchQuery{Query: tt.query, Province: tt.province, Kind: KindPF, Limit: 100})
		if err != nil {
			t.Errorf("%s: %v", tt.query, err)
			continue
		}
		var got []string
		for _, p := range res.Posts {
			got = append(got, p.Code)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%s (province %q) = %v, want %s", tt.query, tt.province, got, tt.want)
		}
		message := ""
		for _, w := range res.Warnings {
			if w.Code == "place_name_in_query" {
				message += w.Message
			}
		}
		if (message != "") != (tt.hint != "") || !strings.Contains(message, tt.hint) {
			t.Errorf("%s (province %q): warning %q, want %q", tt.query, tt.province, message, tt.hint)
		}
	}
}

func TestPlaceNamesBelongToKnownProvinces(t *testing.T) {
	for _, p := range placeNames {
		if _, ok := provinceByCode(p.province); !ok || len(p.names) < 2 {
			t.Errorf("place = %+v", p)
		}
		for _, n := range p.names {
			if foldText(n) != n {
				t.Errorf("%q is not folded", n)
			}
		}
	}
}

func TestOfficialMinistryNameWithATypo(t *testing.T) {
	for _, name := range []string{"Ministerio para la Transición Ecológica y el Reto Demográfico", "Ministerio para Transición Ecológica y Reto el Demográfico"} {
		if b, err := findBody(name); err != nil || b == nil || b.code != "50680" {
			t.Errorf("%s = %+v, %v", name, b, err)
		}
	}
}
