package rpt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

func TestCivilServantPost(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Post(ctx, PostQuery{Code: "5448938"})
	if err != nil || len(res.Posts) != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	p := res.Posts[0]
	if p.Kind != KindPF || p.Labour != nil || *p.CivilServant.Level != 24 || *p.CivilServant.SpecificSupplement != 20090.56 ||
		text(p.CivilServant.Group) != "A1A2" || text(p.Title) != "JEFE / JEFA DE SECCION LARGA" || text(p.ShortTitle) != "JEFE / JEFA DE SECCION" ||
		p.Status != "V" || p.Ministry.Code != "50244" || p.Location.Province.Code != "28" || p.Residence != nil || p.CivilServant.Degrees != nil {
		t.Errorf("post = %+v %+v", p, p.CivilServant)
	}
	if s := res.Sources[0]; s.Attribution != AttributionText || text(s.SnapshotDate) != "2026-10-01" || text(s.ExtractionDate) != "2026-10-05" || text(s.LastModified) != "2026-10-14T11:50:28Z" {
		t.Errorf("source = %+v", s)
	}
}

func TestLabourPostHasNoCivilServantFields(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Post(ctx, PostQuery{Code: "4901697"})
	if err != nil {
		t.Fatal(err)
	}
	p := res.Posts[0]
	if p.CivilServant != nil || text(p.Title) != "M1 - MANTENIMIENTO GENERAL" || text(p.Labour.Group) != "M1" || text(p.Labour.Specialty) != "0138" ||
		text(p.Labour.SingularSupplement) != "E6 471.60" || text(p.Unit.Name) != "SECRETARIA GENERAL" || p.Residence.Province.Code != "08" {
		t.Errorf("post = %+v %+v", p, p.Labour)
	}
	raw, _ := json.Marshal(p)
	for _, field := range []string{"level", "specific_supplement_eur", "civil_servant"} {
		if strings.Contains(string(raw), field) {
			t.Errorf("a labour post shows %s: %s", field, raw)
		}
	}
}

func TestCodeInBothWorkbooks(t *testing.T) {
	c, _ := newTestClient(t)
	res, err := c.Post(ctx, PostQuery{Code: "1000214"})
	if err != nil || len(res.Posts) != 2 || res.Posts[0].Kind != KindPF || res.Posts[1].Kind != KindPL || !codes(res.Warnings)["code_in_both_kinds"] {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if res, err = c.Post(ctx, PostQuery{Code: "1000214", Kind: KindPL}); err != nil || len(res.Posts) != 1 || res.Posts[0].Kind != KindPL {
		t.Errorf("result = %+v, %v", res, err)
	}
	var missing *NotFoundError
	for _, q := range []PostQuery{{Code: "1"}, {Code: "5448674", Kind: KindPL}, {Code: "5448674", Ministry: "MAPA"}} {
		if _, err := c.Post(ctx, q); !errors.As(err, &missing) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

func TestSearchFilters(t *testing.T) {
	c, _ := newTestClient(t)
	for name, tt := range map[string]struct {
		q    SearchQuery
		want string
	}{
		"everything":        {SearchQuery{}, "5448674 5448938 5448939 5500001 1000214 5600001 5600002 5600003 4901697 4901698 1000214"},
		"kind":              {SearchQuery{Kind: KindPL}, "4901697 4901698 1000214"},
		"status":            {SearchQuery{Status: "V"}, "5448938 5500001 5600002 4901697"},
		"province":          {SearchQuery{Province: "Álava"}, "5448939"},
		"abroad":            {SearchQuery{Province: "extranjero"}, "4901698"},
		"level":             {SearchQuery{Level: 26}, "5448939 1000214"},
		"single group":      {SearchQuery{Group: "a2"}, "5448938 5600001 5600002"},
		"combined group":    {SearchQuery{Group: "A2C1"}, "5600001 5600002"},
		"PF group E":        {SearchQuery{Group: "E"}, "5600003"},
		"PL group E1":       {SearchQuery{Group: "E1"}, "4901698"},
		"words":             {SearchQuery{Query: "sección jefa"}, "5448938"},
		"words of the unit": {SearchQuery{Query: "secretaría mantenimiento"}, "4901697"},
		"part of a word":    {SearchQuery{Query: "eterinario"}, ""},
		"ministry":          {SearchQuery{Ministry: "MAPA", Status: "NV"}, "5448939 4901698"},
	} {
		tt.q.Limit = 100
		res, err := c.Search(ctx, tt.q)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var got []string
		for _, p := range res.Posts {
			got = append(got, p.Code)
		}
		if strings.Join(got, " ") != tt.want || res.Matched.Posts != len(got) || res.Truncated {
			t.Errorf("%s = %v, want %s", name, got, tt.want)
		}
		if ws := codes(res.Warnings); !ws["vacancy_status_not_legal"] || ws["level_only_for_pf"] != (tt.q.Level != 0) {
			t.Errorf("%s: warnings = %v", name, ws)
		}
	}
	res, err := c.Search(ctx, SearchQuery{Limit: 2})
	if err != nil || res.Returned != 2 || !res.Truncated || res.Matched.Posts != 11 || res.ByKind.PF.Posts != 8 || res.ByKind.PL.MarkedVacant != 1 {
		t.Errorf("result = %+v, %v", res, err)
	}
	if res, _ = c.Search(ctx, SearchQuery{Limit: 1, Level: 30, Kind: KindAll}); res.ByKind.PL != nil {
		t.Error("labour posts were not read, so their count must be null")
	}
	if res, _ = c.Search(ctx, SearchQuery{Limit: 1, Query: "nothing"}); res.ByKind.PL == nil || res.ByKind.PL.Posts != 0 || res.Posts == nil {
		t.Error("labour posts were read, so their count must be zero")
	}
}

func TestVacanciesAndStats(t *testing.T) {
	c, _ := newTestClient(t)
	v, err := c.Vacancies(ctx, VacancyQuery{})
	if err != nil || v.Total != (Counts{Posts: 11, MarkedVacant: 4, NotVacant: 7}) || len(v.ByMinistry) != 6 || text(v.ByMinistry[0].Key) != "50244" || v.ByMinistry[0].Posts != 4 {
		t.Fatalf("vacancies = %+v, %v", v, err)
	}
	if !strings.Contains(v.Warnings[0].Message, StatusNotice) {
		t.Errorf("warnings = %+v", v.Warnings)
	}
	find := func(groups []Group, kind, key string) *Group {
		for i, g := range groups {
			if g.Kind == kind && text(g.Key) == key {
				return &groups[i]
			}
		}
		return &Group{}
	}
	if g := find(v.ByProvince, "", "01"); text(g.Name) != "Araba/Álava" || g.Posts != 1 {
		t.Errorf("province = %+v", g)
	}
	for by, check := range map[string]func(*StatsResult) bool{
		"ministry": func(r *StatsResult) bool {
			return text(find(r.Groups, "", "31683").Name) == "PRESIDENCIA DEL GOBIERNO A.P." && r.Total.Posts == 11
		},
		"province": func(r *StatsResult) bool { return find(r.Groups, "", "28").Posts == 8 },
		"level": func(r *StatsResult) bool {
			return r.Total.Posts == 8 && r.ByKind.PL == nil && text(r.Groups[0].Key) == "30" && codes(r.Warnings)["level_only_for_pf"]
		},
		"group": func(r *StatsResult) bool {
			return find(r.Groups, KindPF, "<nil>").Posts == 1 && find(r.Groups, KindPL, "E1").Posts == 1 && find(r.Groups, KindPF, "A1").Posts == 2
		},
	} {
		if r, err := c.Stats(ctx, by, KindAll); err != nil || !check(r) {
			t.Errorf("%s = %+v, %v", by, r, err)
		}
	}
}

func TestKeys(t *testing.T) {
	c, _ := newTestClient(t)
	for code, want := range map[string]string{
		"ex11":      "pf|ADSCRIPCION A CUERPOS|EX11|EX12+EX13+EX14",
		"D.H":       "pf|OBSERVACIONES|D.H|DISPONIBILIDAD HORARIA",
		"D7  1.1 I": "pl|COMPLEMENTOS SINGULARES|D7 1.1 I|COMPLEMENTO SINGULAR DE PUESTO D7 1.1 I",
		"G1":        "pl|GRUPOS PROFESIONALES|G1|GRUPO PROFESIONAL 1 III CUAGE;pl|GRUPOS PROFESIONALES|G1|GRUPO PROFESIONAL 1",
		"V":         "pf|ESTADOS|V|VACANTE;pl|ESTADOS|V|VACANTE",
	} {
		res, err := c.Keys(ctx, KeysQuery{Code: code})
		if err != nil {
			t.Errorf("%s: %v", code, err)
			continue
		}
		var got []string
		for _, k := range res.Keys {
			got = append(got, strings.Join([]string{k.Kind, k.Section, k.Code, k.Description}, "|"))
		}
		if strings.Join(got, ";") != want || !codes(res.Warnings)["vacancy_status_not_legal"] || text(res.Sources[0].SnapshotDate) != "2026-10-01" {
			t.Errorf("%s = %v", code, got)
		}
	}
	if res, err := c.Keys(ctx, KeysQuery{Code: "416"}); err != nil || !res.Keys[0].OutOfOrder || !codes(res.Warnings)["section_out_of_order"] {
		t.Errorf("416 = %+v, %v", res, err)
	}
	if res, err := c.Keys(ctx, KeysQuery{Kind: KindPF}); err != nil || len(res.Keys) != 9 || res.Keys[0].Code != "" {
		t.Errorf("all keys = %+v, %v", res, err)
	}
	var missing *NotFoundError
	if _, err := c.Keys(ctx, KeysQuery{Code: "ZZZ"}); !errors.As(err, &missing) {
		t.Errorf("ZZZ: %v", err)
	}
	// The live PL workbook of the tax agency has no key sheet.
	if res, err := c.Keys(ctx, KeysQuery{Code: "V", Ministry: "AEAT"}); err != nil || len(res.Keys) != 1 || !codes(res.Warnings)["no_key_sheet"] {
		t.Errorf("AEAT = %+v, %v", res, err)
	}
}

func TestInfoDownloadsNoWorkbook(t *testing.T) {
	c, srv := newTestClient(t)
	res, err := c.Info(ctx)
	if err != nil || srv.Hits.Load() != 1 || text(res.UpdateNotice) != "Información actualizada a 1 de octubre de 2026" || len(res.Workbooks) != 2 || len(res.Ministries) != 4 {
		t.Fatalf("info = %+v, %v", res, err)
	}
	if m := res.Ministries[0]; m.Acronym != "MAPA" || m.Name != "Ministerio de Agricultura, Pesca y Alimentación" {
		t.Errorf("ministry = %+v", m)
	}
}

func TestInvalidQueriesMakeNoRequest(t *testing.T) {
	c, srv := newTestClient(t)
	var bad *ValidationError
	for name, err := range map[string]error{
		"limit 0":           second(c.Search(ctx, SearchQuery{})),
		"limit 501":         second(c.Search(ctx, SearchQuery{Limit: 501})),
		"level 31":          second(c.Search(ctx, SearchQuery{Limit: 1, Level: 31})),
		"level of PL":       second(c.Search(ctx, SearchQuery{Limit: 1, Level: 20, Kind: KindPL})),
		"kind":              second(c.Search(ctx, SearchQuery{Limit: 1, Kind: "PF"})),
		"status":            second(c.Search(ctx, SearchQuery{Limit: 1, Status: "v"})),
		"group":             second(c.Search(ctx, SearchQuery{Limit: 1, Group: "A1/A2"})),
		"query":             second(c.Search(ctx, SearchQuery{Limit: 1, Query: "..."})),
		"province":          second(c.Search(ctx, SearchQuery{Limit: 1, Province: "Lisboa"})),
		"ambiguous":         second(c.Vacancies(ctx, VacancyQuery{Ministry: "agencia"})),
		"empty words":       second(c.Vacancies(ctx, VacancyQuery{Ministry: "ministerio de la"})),
		"BiDi":              second(c.Vacancies(ctx, VacancyQuery{Ministry: "a\u202eb"})),
		"post code":         second(c.Post(ctx, PostQuery{Code: "x"})),
		"long post code":    second(c.Post(ctx, PostQuery{Code: "123456789"})),
		"key":               second(c.Keys(ctx, KeysQuery{Code: strings.Repeat("a", 101)})),
		"stats without by":  second(c.Stats(ctx, "", "")),
		"stats by city":     second(c.Stats(ctx, "city", "")),
		"stats PL by level": second(c.Stats(ctx, "level", KindPL)),
	} {
		if !errors.As(err, &bad) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if srv.Hits.Load() != 0 {
		t.Errorf("invalid queries made %d requests", srv.Hits.Load())
	}
}

func second[T any](_ T, err error) error { return err }

func TestParseValues(t *testing.T) {
	num := func(s string) cell { return cell{cellNumber, s} }
	txt := func(s string) cell { return cell{cellText, s} }
	for in, want := range map[cell]string{num("46296"): "2026-10-01", num("46296.5"): "2026-10-01", txt("05/10/2026"): "2026-10-05"} {
		if got, ok := parseDate(in); !ok || got != want {
			t.Errorf("%v = %s", in, got)
		}
	}
	for _, in := range []cell{num("0x1p4"), num("1"), num("NaN"), txt("10/31/2026"), txt("46296"), txt("01/10/1026"), {}, {cellOther, "46296"}} {
		if got, ok := parseDate(in); ok {
			t.Errorf("%v accepted as %s", in, got)
		}
	}
	for _, in := range []string{"0x10", "1_000", "Inf", "NaN", "1,5", "-5", "", "1e300"} {
		if f, ok := parseAmount(num(in)); ok {
			t.Errorf("amount %q accepted as %v", in, f)
		}
	}
	for _, in := range []string{"0", "31", "+5", "-1", "5.0", "0x1", ""} {
		if n, ok := parseLevel(txt(in)); ok {
			t.Errorf("level %q accepted as %d", in, n)
		}
	}
}

// Values that are not numbers become null with a warning, never zero.
func TestUnreadableNumbersAreNull(t *testing.T) {
	c, srv := newTestClient(t)
	srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, rpttest.KeysPF(),
		rpttest.PF("50244", "28", "7", "X", "0x1E", rpttest.Number("0x1p-2"), "A1", "RESERVADO"),
		rpttest.PF("50244", "28", "8", "X", "", nil, "A1", "NV"),
		rpttest.PF("50244", "28", "", "X", "", nil, "A1", "NV")))
	res, err := c.Search(ctx, SearchQuery{Kind: KindPF, Limit: 5})
	if err != nil || len(res.Posts) != 2 || res.Matched.OtherStatus != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	for _, p := range res.Posts {
		if p.CivilServant.Level != nil || p.CivilServant.SpecificSupplement != nil {
			t.Errorf("post = %+v", p.CivilServant)
		}
	}
	if ws := codes(res.Warnings); !ws["unreadable_numbers"] || !ws["rows_without_code"] || !ws["unknown_status"] {
		t.Errorf("warnings = %+v", res.Warnings)
	}
}

func TestColumnsAreMappedByHeader(t *testing.T) {
	c, srv := newTestClient(t)
	shift := func(row []any) []any { return append([]any{"new"}, row...) } // an inserted column
	header := shift(rpttest.HeaderPF)
	header[0] = "Ejercicio"
	header[31] = "Notas" // was Observaciones, which is optional
	srv.SetBody(rpttest.NationalPF, rpttest.National(header, rpttest.KeysPF(), shift(rpttest.NationalRowsPF()[0])))
	res, err := c.Post(ctx, PostQuery{Code: "5448674", Kind: KindPF})
	if err != nil || res.Posts[0].Observations != nil || *res.Posts[0].CivilServant.Level != 30 || !codes(res.Warnings)["missing_columns"] {
		t.Fatalf("result = %+v, %v", res, err)
	}

	for name, change := range map[string]func([]any){
		"missing column":   func(h []any) { h[15] = "Otro" },
		"repeated column":  func(h []any) { h[16] = "Nivel" },
		"no name column":   func(h []any) { h[1] = "Otro" },
		"header not found": func(h []any) { h[0] = "Otro" },
		"other kind":       func(h []any) { copy(h, rpttest.HeaderPL) },
	} {
		c, srv := newTestClient(t)
		header := append([]any(nil), rpttest.HeaderPF...)
		change(header)
		srv.SetBody(rpttest.NationalPF, rpttest.National(header, rpttest.KeysPF(), rpttest.NationalRowsPF()...))
		var up *UpstreamError
		if _, err := c.Post(ctx, PostQuery{Code: "5448674", Kind: KindPF}); !errors.As(err, &up) || !strings.Contains(up.Message, "unexpected format") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSnapshotDateMismatchIsReported(t *testing.T) {
	c, srv := newTestClient(t)
	next := strings.Replace(rpttest.NationalPL, "261001", "270101", 1)
	srv.SetBody(LandingPath, []byte(rpttest.MinistryPage(next)))
	srv.SetBody(next, rpttest.National(rpttest.HeaderPL, rpttest.KeysPL(), rpttest.NationalRowsPL()...))
	res, err := c.Vacancies(ctx, VacancyQuery{})
	if err != nil || !codes(res.Warnings)["snapshot_date_mismatch"] {
		t.Fatalf("result = %+v, %v", res, err)
	}
}

// A small file can repeat long shared strings in every row.
func TestRetainedTextIsLimited(t *testing.T) {
	flood := func(size, rows int) []byte {
		row := rpttest.PF("50244", "28", "1", "X", "30", 1, "A1", "V")
		for _, i := range []int{1, 3, 5, 7, 9, 11, 13, 14, 21, 22, 23, 25, 27, 29, 30} {
			row[i] = strings.Repeat("A", size)
		}
		list := make([][]any, rows)
		for i := range list {
			list[i] = row
		}
		return rpttest.National(rpttest.HeaderPF, rpttest.KeysPF(), list...)
	}
	calls := map[string]func(*Client) error{
		"search":    func(c *Client) error { return second(c.Search(ctx, SearchQuery{Kind: KindPF, Limit: MaxLimit})) },
		"post":      func(c *Client) error { return second(c.Post(ctx, PostQuery{Code: "1", Kind: KindPF})) },
		"vacancies": func(c *Client) error { return second(c.Vacancies(ctx, VacancyQuery{Kind: KindPF})) },
		"stats":     func(c *Client) error { return second(c.Stats(ctx, "ministry", KindPF)) },
	}
	for name, call := range calls {
		c, srv := newTestClient(t)
		srv.SetBody(rpttest.NationalPF, flood(maxFieldBytes+1, 1))
		if err := call(c); err == nil || !strings.Contains(err.Error(), "too long") {
			t.Errorf("%s with a long cell: %v", name, err)
		}
	}
	c, srv := newTestClient(t)
	srv.SetBody(rpttest.NationalPF, flood(maxFieldBytes, MaxLimit+1))
	if err := calls["search"](c); err != nil { // 3.7 MiB
		t.Errorf("search: %v", err)
	}
	b := &textBudget{used: maxRetainedBytes - 1}
	if _, err := b.text(cell{cellText, "ab"}, 10); err == nil {
		t.Error("the budget was exceeded")
	}

	// Key sheets have the same limits.
	keys := func(lines ...string) rpttest.Sheet {
		s := rpttest.Sheet{Name: "Claves Utilizadas"}
		for _, l := range lines {
			s.Rows = append(s.Rows, []any{l})
		}
		return s
	}
	many := make([]string, 1100)
	for i := range many {
		many[i] = "K     " + strings.Repeat("A", maxKeyBytes-10)
	}
	for name, sheet := range map[string]rpttest.Sheet{"long line": keys("K     " + strings.Repeat("A", maxKeyBytes)), "many lines": keys(many...)} {
		c, srv := newTestClient(t)
		srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, sheet))
		var up *UpstreamError
		if _, err := c.Keys(ctx, KeysQuery{Kind: KindPF}); !errors.As(err, &up) {
			t.Errorf("keys, %s: %v", name, err)
		}
	}
}

func TestTooManyGroups(t *testing.T) {
	c, srv := newTestClient(t)
	rows := make([][]any, maxGroups+1)
	for i := range rows {
		rows[i] = rpttest.PF(strings.Repeat("1", i%20+1)+strings.Repeat("2", i/20+1), "28", "1", "X", "30", 1, "A1", "V")
	}
	srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, rpttest.KeysPF(), rows...))
	if _, err := c.Stats(ctx, "ministry", KindPF); err == nil || !strings.Contains(err.Error(), "too many values") {
		t.Errorf("err = %v", err)
	}
}

// National workbooks are read one at a time. Ministry workbooks do not wait for them.
func TestNationalScansAreSerialized(t *testing.T) {
	c, srv := newTestClient(t)
	var active, peak atomic.Int32
	srv.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/total/") {
			peak.Store(max(peak.Load(), active.Add(1)))
			time.Sleep(20 * time.Millisecond)
			active.Add(-1)
		}
		return false
	}
	var wg sync.WaitGroup
	for _, kind := range []string{KindPF, KindPL, KindAll, KindPL} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Vacancies(ctx, VacancyQuery{Kind: kind}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() != 1 {
		t.Errorf("%d national downloads at once", peak.Load())
	}

	c.national <- struct{}{} // a national scan is running
	short, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := c.Vacancies(short, VacancyQuery{Ministry: "MAPA"}); err != nil {
		t.Errorf("a ministry query waited: %v", err)
	}
	waiting, cancelWaiting := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancelWaiting()
	if _, err := c.Vacancies(waiting, VacancyQuery{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	<-c.national
}

// Very short keys stay far below the text limit, but each one still costs memory and output.
func TestNumberOfKeysIsLimited(t *testing.T) {
	workbook := func(n int, line func(i int) string) []byte {
		s := rpttest.Sheet{Name: "Claves Utilizadas"}
		for i := range n {
			s.Rows = append(s.Rows, []any{rpttest.Inline(line(i))})
		}
		return rpttest.National(rpttest.HeaderPF, s)
	}
	uncoded := func(i int) string { return strconv.Itoa(i) }
	coded := func(i int) string { return "X  " + strconv.Itoa(i) }
	for name, tt := range map[string]struct {
		code string
		n    int
		line func(int) string
		want string
	}{
		"list at the limit":     {"", maxKeys, uncoded, ""},
		"list above the limit":  {"", maxKeys + 1, uncoded, "too many keys"},
		"code at the limit":     {"X", maxKeys, coded, ""},
		"code above the limit":  {"X", maxKeys + 1, coded, "too many keys"},
		"repeated line":         {"", maxRetainedBytes/keyOverhead + 1, func(int) string { return "X  1" }, "too large"},
		"repeated line, a code": {"X", maxRetainedBytes/keyOverhead + 1, func(int) string { return "X  1" }, "too large"},
	} {
		c, srv := newTestClient(t)
		srv.SetBody(rpttest.NationalPF, workbook(tt.n, tt.line))
		res, err := c.Keys(ctx, KeysQuery{Kind: KindPF, Code: tt.code})
		if tt.want == "" {
			if err != nil || len(res.Keys) != tt.n {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		var up *UpstreamError
		if !errors.As(err, &up) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tt.want)
		}
	}
}

// The live line of H.2 ends with a line break inside the cell.
func TestKeyWithALineBreak(t *testing.T) {
	c, srv := newTestClient(t)
	sheet := rpttest.Sheet{Name: "Claves Utilizadas", Rows: [][]any{{"10.- OBSERVACIONES\n"}, {"H.2     \"Estos puestos podran desarrollar\nsu actividad\". \r\n"}}}
	srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, sheet))
	res, err := c.Keys(ctx, KeysQuery{Code: "H.2", Kind: KindPF})
	if err != nil {
		t.Fatal(err)
	}
	if k := res.Keys[0]; len(res.Keys) != 1 || k.Code != "H.2" || k.Description != `"Estos puestos podran desarrollar su actividad".` || k.Section != "OBSERVACIONES" {
		t.Errorf("keys = %+v", res.Keys)
	}
}

// A single space is enough before a quoted explanation.
func TestKeyBeforeAQuotation(t *testing.T) {
	c, srv := newTestClient(t)
	sheet := rpttest.Sheet{Name: "Claves Utilizadas", Rows: [][]any{
		{"10.- OBSERVACIONES"},
		{`H.2 "Estos puestos podran desarrollar`},
		{`SEGUN "CONVENIO"`},
	}}
	srv.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, sheet))
	res, err := c.Keys(ctx, KeysQuery{Code: "h.2", Kind: KindPF})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Keys) != 1 || res.Keys[0].Code != "H.2" || res.Keys[0].Description != `"Estos puestos podran desarrollar` || res.Keys[0].Section != "OBSERVACIONES" {
		t.Errorf("keys = %+v", res.Keys)
	}
	if res, err = c.Keys(ctx, KeysQuery{Kind: KindPF}); err != nil || len(res.Keys) != 2 || res.Keys[1].Code != "" || res.Keys[1].Description != `SEGUN "CONVENIO"` {
		t.Errorf("a word before a quotation is not a code: %+v, %v", res, err)
	}
}

// Without a workbook, the portal page that shows its absence is the source.
func TestNoWorkbookCitesThePortalPage(t *testing.T) {
	c, srv := newTestClient(t)
	search, err := c.Search(ctx, SearchQuery{Ministry: "MHAC", Kind: KindPL, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	vacancies, err := c.Vacancies(ctx, VacancyQuery{Ministry: "MHAC", Kind: KindPL})
	if err != nil {
		t.Fatal(err)
	}
	if !codes(search.Warnings)["no_workbook"] || search.ByKind.PL != nil {
		t.Errorf("result = %+v", search)
	}
	for name, sources := range map[string][]Source{"search": search.Sources, "vacancies": vacancies.Sources} {
		if len(sources) != 1 {
			t.Errorf("%s: sources = %+v", name, sources)
			continue
		}
		if s := sources[0]; s.Attribution != AttributionText || s.LegalNotice != LegalNoticeURL || s.URL != srv.URL+rpttest.HaciendaPage || s.SnapshotDate != nil {
			t.Errorf("%s: source = %+v", name, s)
		}
	}
}

// countingSlot records whether the caller holds its execution slot.
type countingSlot struct {
	held               bool
	releases, acquires int
}

func (s *countingSlot) Release() { s.held = false; s.releases++ }

func (s *countingSlot) Acquire(ctx context.Context) error {
	s.acquires++
	if err := ctx.Err(); err != nil {
		return err
	}
	s.held = true
	return nil
}

func TestSlotIsReleasedWhileWaitingForANationalScan(t *testing.T) {
	c, _ := newTestClient(t)
	free := &countingSlot{held: true}
	if _, err := c.Vacancies(WithSlot(ctx, free), VacancyQuery{}); err != nil || free.releases != 0 {
		t.Errorf("without a wait: %+v, %v", free, err)
	}
	for name, call := range map[string]func(context.Context) error{
		"vacancies": func(ctx context.Context) error { return second(c.Vacancies(ctx, VacancyQuery{})) },
		"keys":      func(ctx context.Context) error { return second(c.Keys(ctx, KeysQuery{})) },
	} {
		c.national <- struct{}{} // a national scan is running
		slot := &countingSlot{held: true}
		waiting, cancel := context.WithTimeout(WithSlot(ctx, slot), 30*time.Millisecond)
		if err := call(waiting); !errors.Is(err, context.DeadlineExceeded) || slot.held || slot.releases != 1 {
			t.Errorf("%s: %+v, %v", name, slot, err)
		}
		cancel()

		slot = &countingSlot{held: true}
		time.AfterFunc(30*time.Millisecond, func() { <-c.national })
		if err := call(WithSlot(ctx, slot)); err != nil || !slot.held || slot.releases != 1 || slot.acquires != 1 {
			t.Errorf("%s after a wait: %+v, %v", name, slot, err)
		}
		if len(c.national) != 0 {
			t.Errorf("%s kept the national workbooks", name)
		}
	}
}
