package portal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

// TestTruncationIsNeverSilent covers the main hazard of the source: the portal answers with
// 2,000 rows, HTTP 200, and no notice.
func TestTruncationIsNeverSilent(t *testing.T) {
	c, srv := newTestClient(t)
	res, err := c.Salaries(bg, Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.PortalTotal != portaltest.SalaryTotal || res.ExportedRows != ExportCap || !res.Truncated || res.TotalMatched != ExportCap {
		t.Errorf("coverage = %+v, page = %+v", res.Coverage, res.Page)
	}
	if got := codes(res.Warnings); !got[WarnTruncated] || got[WarnRowCount] {
		t.Errorf("warnings = %+v", res.Warnings)
	}
	i := slices.IndexFunc(res.Warnings, func(w Warning) bool { return w.Code == WarnTruncated })
	for _, want := range []string{"2406", "2000", "--ministry", "--year", "--query"} {
		if !strings.Contains(res.Warnings[i].Message, want) {
			t.Errorf("warning lacks %q: %s", want, res.Warnings[i].Message)
		}
	}
	if _, err := c.Agreements(bg, Query{Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if got := srv.Asked(); !reflect.DeepEqual(got, []int{2000, 2000}) {
		t.Errorf("nResultados = %v, must never exceed 2000", got)
	}
}

func TestCompleteExportsAskForTheTrueTotal(t *testing.T) {
	c, srv := newTestClient(t)
	res, err := c.Severance(bg, Query{Limit: 10})
	if err != nil || res.Truncated || res.PortalTotal != portaltest.SeveranceTotal || res.ExportedRows != portaltest.SeveranceTotal || len(res.Warnings) != 0 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if got := srv.Asked(); !reflect.DeepEqual(got, []int{portaltest.SeveranceTotal}) {
		t.Errorf("nResultados = %v", got)
	}
}

func TestRowCountMismatchIsReported(t *testing.T) {
	head := portaltest.Headers[portaltest.Severance]
	row := []any{"A", "B", "C", "13/07/2021", "01/08/2021", "07/11/2021", 1, 2}
	for name, tt := range map[string]struct {
		rows      int
		truncated bool
	}{"fewer": {1, true}, "none": {0, true}, "more": {3, false}} {
		t.Run(name, func(t *testing.T) {
			c, srv := newTestClient(t)
			rows := [][]any{head}
			for range tt.rows {
				rows = append(rows, row)
			}
			srv.SetExport(portaltest.Severance, portaltest.Export(rows...))
			res, err := c.Severance(bg, Query{Limit: 10})
			if err != nil || res.ExportedRows != tt.rows || res.Truncated != tt.truncated || !codes(res.Warnings)[WarnRowCount] {
				t.Errorf("result = %+v, %v", res, err)
			}
		})
	}
}

func TestYearAndMinistryAreAppliedByThePortal(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Salaries(bg, Query{Ministry: "exteriores", Limit: 1})
	if err != nil || !res.Truncated || res.PortalTotal != portaltest.ForeignSalaryTotal {
		t.Fatalf("one ministry can exceed the cap: %+v, %v", res, err)
	}
	res, err = c.Salaries(bg, Query{Ministry: "E05023901", Year: 2025, Limit: 1, Offset: 3})
	if err != nil || res.Truncated || res.PortalTotal != portaltest.ForeignSalariesIn2025 || *res.Rows[0].Year != 2025 || *res.Rows[0].Position != "EMBAJADOR EN PAÍS 100" || *res.NextOffset != 4 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if !reflect.DeepEqual(res.Filters.Ministry.Codes, []string{"E04585801", "E05023901"}) || *res.Filters.Year != 2025 {
		t.Errorf("filters = %+v", res.Filters)
	}
	if !codes(res.Warnings)[WarnMinistryGap] {
		t.Errorf("a ministry filter must mention its gap: %+v", res.Warnings)
	}
	if len(res.Sources) != 3 {
		t.Errorf("sources = %+v", res.Sources)
	}
}

func TestActiveFilter(t *testing.T) {
	c, _ := newTestClient(t)
	for name, tt := range map[string]struct {
		active *bool
		want   int
	}{"both": {nil, 3}, "active": {ptr(true), portaltest.EqualityActiveTotal}, "expired": {ptr(false), 1}} {
		res, err := c.Agreements(bg, Query{Ministry: "Igualdad", Active: tt.active, Limit: 10})
		if err != nil || res.PortalTotal != tt.want || len(res.Rows) != tt.want {
			t.Errorf("%s: %+v, %v", name, res, err)
			continue
		}
		for _, r := range res.Rows {
			if tt.active != nil && *r.Active != *tt.active {
				t.Errorf("%s: row = %+v", name, r)
			}
		}
	}
}

// TestIgnoredFiltersAreDetected covers a portal that drops a parameter. It answers with the
// total of all years, which must not be taken for the total of one.
func TestIgnoredFiltersAreDetected(t *testing.T) {
	c, srv := newTestClient(t)
	srv.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		q := r.URL.Query()
		q.Del("anyo")
		r.URL.RawQuery = q.Encode()
		return false
	}
	if _, err := c.Salaries(bg, Query{Year: 2025, Limit: 1}); err == nil || !strings.Contains(err.Error(), "did not apply the requested filters") {
		t.Errorf("err = %v", err)
	}
}

func TestRowsOutsideOfTheFiltersAreLeftOut(t *testing.T) {
	c, srv := newTestClient(t)
	srv.SetExport(portaltest.Agreements, portaltest.Export(portaltest.Headers[portaltest.Agreements],
		[]any{"Uno", "M", "Convenio", "Sí"}, []any{"Dos", "M", "Convenio", "No"}))
	res, err := c.Agreements(bg, Query{Ministry: "igualdad", Active: ptr(true), Limit: 5})
	if err != nil || len(res.Rows) != 1 || *res.Rows[0].Title != "Uno" || !codes(res.Warnings)[WarnFilterMismatch] {
		t.Errorf("result = %+v, %v", res, err)
	}
}

func TestQueryMatchesWholeWordsLocally(t *testing.T) {
	c, _ := newTestClient(t)
	for query, want := range map[string]int{"telefonica": 2, "TELEFÓNICA españa": 1, "tele": 0, "reingreso interior": 1, "ejemplo": 3, "zzz": 0} {
		res, err := c.RevolvingDoor(bg, Query{Text: query, Limit: 10})
		if err != nil || res.TotalMatched != want || res.Filters.PortalTerm != "" || res.Rows == nil {
			t.Errorf("%s: %+v, %v", query, res, err)
		}
	}
	// "company" looks at one column only.
	for company, want := range map[string]int{"telefonica": 2, "interior": 0} {
		if res, err := c.RevolvingDoor(bg, Query{Company: company, Limit: 10}); err != nil || res.TotalMatched != want {
			t.Errorf("company %s: %+v, %v", company, res, err)
		}
	}
}

func TestFoldText(t *testing.T) {
	for in, want := range map[string]string{"ESPAÑA, S.A.": "espana s a", "Col·laboració  Łódź": "collaboracio lodz", "e\u0301a": "ea", "¿?": ""} {
		if got := foldText(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestPortalSearchPreselectsLargeSets(t *testing.T) {
	c, srv := newTestClient(t)
	active := ptr(true)
	// Neither word of the first query is unique, but only "malaga" fits in one export. The
	// portal also finds three agreements whose title does not have the word.
	res, err := c.Agreements(bg, Query{Active: active, Text: "ayuntamiento Málaga", Limit: 10})
	if err != nil || res.Truncated || res.Filters.PortalTerm != "málaga malaga" || res.PortalTotal != 9 || res.BasePortalTotal != portaltest.InteriorActiveTotal+portaltest.EqualityActiveTotal || res.TotalMatched != 5 || !codes(res.Warnings)[WarnPortalTextSearch] {
		t.Fatalf("result = %+v, %v", res, err)
	}
	for _, r := range res.Rows {
		if !strings.Contains(*r.Title, "AYUNTAMIENTO DE MÁLAGA") {
			t.Errorf("row = %+v", r)
		}
	}
	// A word that is in too many records does not hide the truncation.
	res, err = c.Agreements(bg, Query{Active: active, Text: "ayuntamiento", Limit: 1})
	if err != nil || !res.Truncated || !codes(res.Warnings)[WarnTruncated] {
		t.Errorf("result = %+v, %v", res, err)
	}
	// An unknown word gives no rows, but the result does not claim to be complete.
	res, err = c.Agreements(bg, Query{Active: active, Text: "zzzqqq", Limit: 1})
	if err != nil || !res.Truncated || res.PortalTotal != res.BasePortalTotal || res.TotalMatched != 0 || res.Filters.PortalTerm != "" {
		t.Errorf("result = %+v, %v", res, err)
	}
	// Words that are too short for the portal's index leave the set as it is.
	res, err = c.Agreements(bg, Query{Active: active, Text: "de", Limit: 1})
	if err != nil || !res.Truncated || res.Filters.PortalTerm != "" {
		t.Errorf("result = %+v, %v", res, err)
	}
	// The number of extra lookups is bounded.
	before := srv.Hits.Load()
	if _, err = c.Agreements(bg, Query{Active: active, Text: "convenio ministerio interior ayuntamiento con del aaa bbb ccc", Limit: 1}); err != nil || srv.Hits.Load()-before > maxNarrowingLookups+2 { // with the page and the export
		t.Errorf("%d requests, %v", srv.Hits.Load()-before, err)
	}
}

func TestEmptySelection(t *testing.T) {
	c, srv := newTestClient(t)
	res, err := c.Salaries(bg, Query{Year: 1999 + 2, Limit: 5})
	if err != nil || res.PortalTotal != 0 || res.Truncated || res.Rows == nil || len(res.Warnings) != 0 || len(srv.Asked()) != 0 {
		t.Errorf("result = %+v, %v", res, err)
	}
}

func TestRowsAreTyped(t *testing.T) {
	c, _ := newTestClient(t)
	dump := func(v any, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	salaries, err := c.Salaries(bg, Query{Ministry: "igualdad", Limit: 5})
	if got := dump(salaries.Rows, err); got != `[{"position":"Ministra de Igualdad","body":"Ministerio de Igualdad","ministry":"Ministerio de Igualdad","gross_annual_pay_eur":83412.5,"year":2025},`+
		`{"position":"Secretaria de Estado","body":"Ministerio de Igualdad","ministry":"Ministerio de Igualdad","gross_annual_pay_eur":null,"year":2024}]` {
		t.Errorf("salaries = %s", got)
	}
	if !codes(salaries.Warnings)[WarnUnreadable] {
		t.Error(`the text "nu" instead of an amount must be reported`)
	}
	zero, err := c.Salaries(bg, Query{Ministry: "interior", Limit: 5})
	if got := dump(zero.Rows, err); !strings.Contains(got, `"gross_annual_pay_eur":0`) {
		t.Errorf("a published 0 must stay 0: %s", got)
	}
	agreements, err := c.Agreements(bg, Query{Ministry: "igualdad", Text: "extremadura", Limit: 1})
	if got := dump(agreements.Rows, err); got != `[{"title":"CONVENIO ENTRE EL MINISTERIO DE IGUALDAD Y LA COMUNIDAD AUTÓNOMA DE EXTREMADURA","ministry":"Ministerio de Igualdad","type":"Convenio","active":true}]` {
		t.Errorf("agreements = %s", got)
	}
	doors, err := c.RevolvingDoor(bg, Query{Limit: 5})
	if got := dump(doors.Rows[1], err); got != `{"name":"EJEMPLO UNO, ANA","former_position":"S.E. DE COMUNICACION","ministry":"PRESIDENCIA DEL GOBIERNO","left_office_date":"2024-12-04","company_or_activity":"Miembro del Consejo Asesor de Telefónica de España, S.A.U.","authorisation_date":"2025-02-25"}` {
		t.Errorf("authorisation = %s", got)
	}
	if doors.Rows[0].LeftOffice != nil || !codes(doors.Warnings)[WarnUnreadable] {
		t.Errorf("31/02/2025 is not a date: %+v", doors.Rows[0])
	}
	severance, err := c.Severance(bg, Query{Limit: 5})
	if got := dump(severance.Rows[1], err); got != `{"name":"Ejemplo Cinco, Marta","ministry":"Ministerio de Economia y Competitividad","former_position":"Ex Presidenta","left_office_date":"2020-12-15","payment_start_date":"2020-12-16","payment_end_date":null,"monthly_amount_eur":10803.09,"total_received_eur":0}` {
		t.Errorf("severance = %s", got)
	}
	if len(severance.Warnings) != 0 {
		t.Errorf("an empty cell is not an error: %+v", severance.Warnings)
	}
}

func TestResolveMinistry(t *testing.T) {
	var list []Ministry
	for _, d := range portaltest.Departments {
		list = append(list, Ministry{Name: d.Name, Codes: strings.Split(d.Codes, ",")})
	}
	for query, want := range map[string]string{
		"igualdad": "E05071601", "Ministerio de Igualdad": "E05071601", "e05071601": "E05071601",
		"PRESIDENCIA DEL GOBIERNO": "EA0008567", "interior": "E00003801", "Ministerio del Interior": "E00003801",
		"E05023901": "E04585801", "asuntos exteriores": "E04585801", "Transición ecológica": "E05024701", "justicia": "E00004101", "rey": "I00000179",
		// The portal publishes "Ministerio para Transición Ecológica y Reto el Demográfico".
		"Ministerio para la Transición Ecológica y el Reto Demográfico": "E05024701", "transición ecológica y el reto demográfico": "E05024701",
		"Ministerio para Transición Ecológica y Reto el Demográfico": "E05024701", "de la Presidencia": "E00004101",
	} {
		if m, err := resolveMinistry(list, query); err != nil || m.Codes[0] != want {
			t.Errorf("%s = %+v, %v", query, m, err)
		}
	}
	if _, err := resolveMinistry(list, "presidencia"); !isValidation(err) || !strings.Contains(err.Error(), "Presidencia del Gobierno; Ministerio de la Presidencia") {
		t.Errorf("ambiguous name: %v", err)
	}
	for _, query := range []string{"Atlantis", "igual", "E99999999"} {
		if _, err := resolveMinistry(list, query); !isNotFound(err) {
			t.Errorf("%s: %v", query, err)
		}
	}
}

func TestMinistriesAndCategories(t *testing.T) {
	c, _ := newTestClient(t)
	list, err := c.Ministries(bg)
	if err != nil || len(list.Ministries) != len(portaltest.Departments) || !reflect.DeepEqual(list.Ministries[2], Ministry{"Ministerio de Asuntos Exteriores, Unión Europea y Cooperación", []string{"E04585801", "E05023901"}}) {
		t.Fatalf("ministries = %+v, %v", list, err)
	}
	res, err := c.Categories(bg)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, info := range res.Categories {
		got[info.Command+" "+info.PortalCategory] = fmt.Sprint(info.PortalTotal, info.FitsOneExport)
	}
	want := map[string]string{
		"salaries retribuciones_ind":        fmt.Sprint(portaltest.SalaryTotal, false),
		"agreements convenios":              fmt.Sprint(portaltest.AgreementTotal, false),
		"revolving-door autorizaciones_ind": fmt.Sprint(portaltest.AuthorisationTotal, true),
		"severance indemnizaciones_ind":     fmt.Sprint(portaltest.SeveranceTotal, true),
	}
	if !reflect.DeepEqual(got, want) || len(res.Sources) != 4 {
		t.Errorf("categories = %v", got)
	}
	for _, name := range []string{"contratos", "subvenciones", "eeppcompatibilidades_ind", "bienesinmuebles_ind"} {
		if !slices.ContainsFunc(res.Excluded, func(e ExcludedCategory) bool { return e.PortalCategory == name && e.Reason != "" }) {
			t.Errorf("%s is not listed as excluded", name)
		}
	}
}

func TestInvalidQueriesMakeNoRequests(t *testing.T) {
	c, srv := newTestClient(t)
	for name, q := range map[string]Query{
		"no limit": {}, "large limit": {Limit: MaxLimit + 1}, "negative offset": {Limit: 1, Offset: -1}, "large offset": {Limit: 1, Offset: MaxOffset + 1},
		"year": {Limit: 1, Year: 25}, "punctuation": {Limit: 1, Text: "--"}, "BiDi": {Limit: 1, Ministry: "a\u202eb"}, "control": {Limit: 1, Company: "a\x07"},
		"long": {Limit: 1, Text: strings.Repeat("a", MaxQueryLength+1)}, "UTF-8": {Limit: 1, Text: "a\xff"},
	} {
		if _, err := c.RevolvingDoor(bg, q); !isValidation(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if srv.Hits.Load() != 0 {
		t.Errorf("%d requests", srv.Hits.Load())
	}
}

func TestSearchPageLayoutChanges(t *testing.T) {
	srv := portaltest.New(t)
	resp, err := http.Get(srv.URL + directory.pagePath())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := readAllCapped(resp.Body, -1, maxPageBytes)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	if p, err := parseSearchPage(raw, directory); err != nil || p.Total != portaltest.SeveranceTotal {
		t.Fatalf("page = %+v, %v", p, err)
	}
	link := page[strings.Index(page, `<a href=`):]
	for name, tt := range map[string]struct{ body, want string }{
		"escaped link":     {strings.ReplaceAll(page, "&inputEncode", "&amp;inputEncode"), ""},
		"heading differs":  {strings.Replace(page, "2 Resultados", "3 Resultados", 1), "unambiguous"},
		"heading gone":     {strings.Replace(page, "Resultados encontrados", "", 1), "unambiguous"},
		"link gone":        {strings.Replace(page, "expTab", "other", 1), "unambiguous"},
		"two links":        {page + link, "unambiguous"},
		"no message":       {strings.Replace(strings.Replace(page, "expTab", "other", 1), "2 Resultados", " Resultados", 1), "unambiguous"},
		"filter not JSON":  {strings.Replace(page, "inputEncode=", "inputEncode=AAAA", 1), "did not apply"},
		"no ministries":    {strings.ReplaceAll(page, "departamento_", "x"), "no ministry filter"},
		"other ministries": {strings.Replace(page, "departamento_seleccionado.I00000179\"\n\ttype", "departamento_seleccionado.I00000178\"\n\ttype", 1), "another layout"},
	} {
		p, err := parseSearchPage([]byte(tt.body), directory)
		if tt.want == "" && (err != nil || p.Total != 2) || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %+v, %v", name, p, err)
		}
	}
}

// TestExportFilterIsThePortalsOwn compares the document with one captured from the live site.
func TestExportFilterIsThePortalsOwn(t *testing.T) {
	const captured = `{"preferencias":{},"idioma_preferido":"es","termino":null,"filtros":{"fecha_desde":null,"tipo":[],"categorias":["convenios"],"idioma":[],"source":null,"fecha_hasta":null,"tags":[],"geo":{"lng":null,"lat":null},"rango":[],"ambito":{"provincias":[],"comunidades_autonomas":[],"tipos_entes":[],"entes":[],"entes_raiz":["E05071601"]},"areas_tematicas":[],"ministerio":[],"historico":"false"},"orden":{"historico":"ASC", "rango":"ASC", "tipo":"ASC", "ministerio":"ASC"}}`
	sel := selection{cat: catAgreements, codes: []string{"E05071601"}, active: ptr(true)}
	raw, err := json.Marshal(sel.exportFilter())
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(captured), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("filter = %s", raw)
	}
	path, err := sel.exportPath(50_057)
	u, parseErr := url.Parse(path)
	if err != nil || parseErr != nil || u.Query().Get("nResultados") != "2000" || u.Query().Get("categoria") != "convenios" {
		t.Errorf("path = %s", path)
	}
}

func TestLoopbackIsMarkedInSources(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Severance(bg, Query{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Sources {
		if s.Transport != TransportLocalLoopbackOverride || s.Attribution != AttributionText || s.LegalNotice != LegalNoticeURL || !strings.HasPrefix(s.URL, "http://127.0.0.1") {
			t.Errorf("source = %+v", s)
		}
	}
	if NewClient().Loopback() {
		t.Error("the official origin is not a loopback override")
	}
}
