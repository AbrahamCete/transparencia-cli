package rpttest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const actual = "/content/dam/transparencia_home/publicidadactiva/organizacionyempleo/rpt/actual/"

// Upstream paths served by Server, in escaped form.
const (
	LandingPath    = "/publicidad-activa/por-materias/organizacion-empleo/relaciones-puestos-trabajo"
	MapaPage       = LandingPath + "/rpt-mapa"
	HaciendaPage   = LandingPath + "/rpt-mhac"
	PresidencyPage = LandingPath + "/rpt-pg"
	JusticePage    = LandingPath + "/rpt-mpjc"
	SpacePage      = LandingPath + "/rpt-mesp"

	NationalPF   = actual + "total/261001-RPT-Tabla%20conjunta-PF.xlsx"
	NationalPL   = actual + "total/261001-RPT-Tabla%20conjunta_PL.xlsx"
	MapaPF       = actual + "mapa/261001-RPT-APA-50244-PF.xlsx"
	MapaPL       = actual + "mapa/261001-RPT-APA-50244-PL.xlsx"
	MapaOldPF    = actual + "mapa/260701-RPT-APA-50244-PF.xlsx"
	HaciendaPF   = actual + "mhac/261001-RPT-HDA-52500-PF.xlsx"
	TaxAgencyPF  = actual + "mhac/aeat/261001-RPT-TB-44-PF.xlsx"
	TaxAgencyPL  = actual + "mhac/aeat/261001-RPT-TB-44-PL.xlsx"
	PresidencyPF = actual + "pg/261001-RPT-PJR-AP-52286-PF.xlsx"
	JusticePF    = actual + "mpjc/261001-RPT-PJR-52286-PF.xlsx"
	SpacePF      = actual + "mesp/261001-RPT-ESP-60001-PF.xlsx"
	AccentPF     = actual + "mapa/pol%C3%ADticas-p%C3%BAblicas/261001-RPT-XEX99-99999-PF.xlsx"
)

// Validators that Server sends for workbooks, copied from the live PF workbook.
const (
	LastModified = "Wed, 14 Oct 2026 11:50:28 GMT"
	ETag         = `"1c174e0-65dcb89912900"`
)

// Serials of the reference and extraction dates, 2026-10-01 and 2026-10-05.
const (
	SnapshotSerial   = 46296
	ExtractionSerial = 46300
)

// Landing imitates the live page, including links that must never be followed.
func Landing() string {
	nav := func(path, acronym, name string) string {
		return fmt.Sprintf(`<li><a href="%[1]s" aria-label="%[2]s"><img src="x.svg"></a>
<a href="%[1]s" class="cmp-navigation__item-link">%[3]s</a></li>`, path, acronym, name)
	}
	return `<!DOCTYPE html><html lang="es"><script>var a = '<a href="` + strings.Replace(NationalPF, "261001", "301001", 1) + `">x</a>';</script>
<!-- <a href="` + strings.Replace(NationalPF, "261001", "291001", 1) + `">x</a> -->` +
		nav(MapaPage, "MAPA", "Ministerio de Agricultura, Pesca y Alimentaci&oacute;n") +
		nav(HaciendaPage, "MHAC", "Ministerio de Hacienda") +
		nav(PresidencyPage, "PG", "Presidencia del Gobierno") +
		nav(SpacePage, "MESP", "Ministerio del Espacio Exterior") + `
<a href="` + LandingPath + `/historico">Hist&oacute;rico</a>
<a href="https://example.com` + strings.Replace(NationalPF, "261001", "281001", 1) + `">PF</a>
<a href="` + strings.Replace(NationalPF, "261001", "260701", 1) + `">PF (julio)</a>
<a href="` + NationalPF + `" title="Personal funcionario">Personal funcionario</a>
<a class="x" href='https://transparencia.gob.es` + NationalPL + `'>Personal laboral</a>
<a href="` + strings.Replace(NationalPF, "261001", "269901", 1) + `">bad date</a>
<p>Información actualizada a 1 de octubre de 2026.</p></html>`
}

// MinistryPage links workbooks.
func MinistryPage(paths ...string) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html>`)
	for _, p := range append(paths, NationalPF) { // the live pages repeat the national links
		fmt.Fprintf(&b, `<a href="%s">XLSX</a>`, p)
	}
	b.WriteString(`<a href="` + actual + `msnd/ingesa/Plantilla%20AP%20Ceuta_17-12-2026.xls">INGESA</a></html>`)
	return b.String()
}

// Headers of the two kinds of workbook, as published.
var (
	HeaderPF = []any{"Minis.", "Denominación Ministerio", "C.Dir", "Denominación C.Dir", "Unidad", "Denominación Unidad", "País U.", "Denominación País U.",
		"Provincia U.", "Denominación Provincia U.", "Localidad U.", "Denominación Localidad U.", "Puesto", "Denominación corta", "Denominación Larga",
		"Nivel", "C.Específ.", "T.Pto.", "Provis.", "Ad.Pu", "Gr/Sb", "Agr.cuer/cuer", "Tit.Académica", "For.Espec.",
		"País", "Denominación País", "Provincia", "Denominación Provincia", "Localidad", "Denominación Localidad", "Observaciones", "Estado"}
	HeaderPL = []any{"Minis.", "Denominación Ministerio", "C.Dir", "Denominación C.Dir", "Unidad", "Descripción", "País U.", "Descripción País U.",
		"Provincia U.", "Descripción Provincia U.", "Localidad U.", "Descripción Localidad U.", "Puesto", "Descripción", "G.Prof.", "Esp.Prof.", "Fam.Prof.",
		"Categoria", "A.F.", "Esp.Lab.", "C.Singular", "C.Horario", "Jor.", "T.A.", "F.E.",
		"País", "Descripción País", "Provincia", "Descripción Provincia", "Localidad", "Descripción Localidad", "Observaciones", "Estado"}
)

// Ministry names as published in the rows.
var names = map[string]string{
	"50239": "MINISTERIO DE ASUNTOS EXTERIORES, UNION EUROPEA Y COOPERACION",
	"50244": "MINISTERIO DE AGRICULTURA, PESCA Y ALIMENTACION",
	"52500": "MINISTERIO DE HACIENDA",
	"44":    "AGENCIA ESTATAL DE ADMINISTRACION TRIBUTARIA",
	"52286": "MINISTERIO DE LA PRESIDENCIA, JUSTICIA Y RELACIONES CON LAS CORTES",
	"31683": "PRESIDENCIA DEL GOBIERNO                                 A.P.",
	"60001": "MINISTERIO DEL ESPACIO EXTERIOR",
	"99999": "ORGANISMO NUEVO",
}

var provinceNames = map[string]string{"28": "MADRID", "01": "ARABA/ALABA", "08": "BARCELONA", "60": "EXTRANJERO",
	"15": "A CORUÑA", "17": "GIRONA", "20": "GIPUZKOA", "25": "LLEIDA"}

// PF builds a civil servant row. level "" and group "" leave the cells empty.
func PF(ministry, province, code, title, level string, supplement any, group, status string) []any {
	return []any{ministry, names[ministry], "50252", "GABINETE DEL MINISTRO", "50252", "GABINETE DEL MINISTRO", "724", "ESPAÑA",
		province, provinceNames[province], "001", provinceNames[province], code, title, title + " LARGA",
		level, supplement, "N", "C", "AE", group, "EX11", "", "",
		"", "", "", "", "", "", "D.H, FC4", status}
}

// PL builds a labour row.
func PL(ministry, province, code, title, group, status string) []any {
	return []any{ministry, names[ministry], "1129", "FONDO ESPAÑOL", "27436-05", "SECRETARIA GENERAL", "724", "ESPAÑA",
		province, provinceNames[province], "001", provinceNames[province], code, title, group, "0138", "",
		"", "", "", " E6 471.60", " DH2 2043.12", "01", "", "",
		"724", "ESPAÑA", "08", "BARCELONA", "001", "BARCELONA", "", status}
}

// NationalRowsPF are the rows of the fake national PF workbook. The first one is a live post.
func NationalRowsPF() [][]any {
	first := PF("50239", "28", "5448674", "ASESOR / ASESORA", "30", 24549.84, "", "NV")
	return [][]any{
		first,
		PF("50244", "28", "5448938", "JEFE / JEFA DE SECCION", "24", Number("20090.560000000001"), "A1A2", "V"),
		PF("50244", "01", "5448939", "VETERINARIO / VETERINARIA", "26", 15000.5, "A1", "NV"),
		PF("52500", "28", "5500001", "GESTOR / GESTORA", "18", 5215.28, "C1C2", "V"),
		PF("44", "08", "1000214", "INSPECTOR / INSPECTORA", "26", 23000, "A1", "NV"),
		PF("52286", "28", "5600001", "ANALISTA", "20", 7000, "A2C1", "NV"),
		PF("52286", "28", "5600002", "ANALISTA", "20", 7000, "A2C1", "V"),
		PF("31683", "28", "5600003", "ESCOLTA", "16", 9000, "E", "NV"),
	}
}

// NationalRowsPL are the rows of the fake national PL workbook. Code 1000214 also exists in
// the PF one.
func NationalRowsPL() [][]any {
	return [][]any{
		PL("50244", "28", "4901697", "M1 - MANTENIMIENTO GENERAL", "M1", "V"),
		PL("50244", "60", "4901698", "E1 - SERVICIOS ADMINISTRATIVOS", "E1", "NV"),
		PL("44", "28", "1000214", "INFORMACION Y ASISTENCIA I 1", "I1", "NV"),
	}
}

func rowsOf(rows [][]any, ministries ...string) [][]any {
	var out [][]any
	for _, r := range rows {
		for _, m := range ministries {
			if r[0] == m {
				out = append(out, r)
			}
		}
	}
	return out
}

func inline(rows [][]any) [][]any {
	out := make([][]any, len(rows))
	for i, r := range rows {
		out[i] = make([]any, len(r))
		for j, v := range r {
			if s, ok := v.(string); ok {
				v = Inline(s)
			}
			out[i][j] = v
		}
	}
	return out
}

// KeysPF is the key sheet of the PF workbooks, with a heading that is out of order.
func KeysPF() Sheet {
	return keySheet("CLAVES UTILIZADAS", "1.- GENERALES:", "LAS ESTABLECIDAS EN LA RESOLUCION CONJUNTA", "4.- TIPO DE PUESTO", "N     NO SINGULARIZADO",
		"7.- ADSCRIPCION A CUERPOS", "EX11     EX12+EX13+EX14", "9.- FORMACIÓN ESPECÍFICA", "300     CERTIFICADO CURSO",
		"4.- TIPO DE PUESTO", "416     PILOTO TRANSPORTE LINEA AEREA", "10.- OBSERVACIONES", "D.H     DISPONIBILIDAD HORARIA       ", "11.- ESTADOS", "NV     NO VACANTE", "V     VACANTE")
}

// KeysPL is the key sheet of the PL workbooks.
func KeysPL() Sheet {
	return keySheet("CLAVES UTILIZADAS", "4.- GRUPOS PROFESIONALES", "G1     GRUPO PROFESIONAL 1 III CUAGE", "G1     GRUPO PROFESIONAL 1",
		"10.- COMPLEMENTOS SINGULARES", "D7 1.1 I     COMPLEMENTO SINGULAR DE PUESTO D7 1.1 I", "17.- ESTADOS", "NV     NO VACANTE", "V     VACANTE")
}

func keySheet(lines ...string) Sheet {
	s := Sheet{Name: "Claves Utilizadas"}
	for _, l := range lines {
		s.Rows = append(s.Rows, []any{l})
	}
	return s
}

// National builds a national workbook: shared strings and serial dates.
func National(header []any, keys Sheet, rows ...[]any) []byte {
	head := [][]any{{"Unidad:", "Tabla completa"}, {"F.Vigencia:", SnapshotSerial}, {"F.Extracción:", ExtractionSerial}, header}
	return Workbook(Sheet{Name: "Relación de puestos", Rows: append(head, rows...)}, keys)
}

// Ministry builds a ministry workbook: inline strings, text dates, and in PL workbooks one
// more line above the header.
func Ministry(header []any, keys Sheet, rows ...[]any) []byte {
	head := [][]any{{"Unidad:", "50244 MINISTERIO"}, {"F.Vigencia:", "01/10/2026"}, {"F.Extracción:", "05/10/2026"}, header}
	if header[5] == "Descripción" {
		head = append([][]any{{"Convenio:", "1000 C.C. UNICO"}}, head...)
	}
	return Workbook(Sheet{Name: "Relación de puestos", Rows: inline(append(head, rows...))}, keys)
}

// Server is a fake Transparency Portal.
type Server struct {
	*httptest.Server
	Hits atomic.Int32
	// Before runs first; it returns true when it has answered the request. Use SetBefore
	// when another process sends the requests.
	Before func(w http.ResponseWriter, r *http.Request) bool

	mu     sync.Mutex
	bodies map[string][]byte
	paths  []string
}

// New starts a fake server.
func New(t testing.TB) *Server {
	t.Helper()
	pf, pl := NationalRowsPF(), NationalRowsPL()
	s := &Server{bodies: map[string][]byte{
		LandingPath:    []byte(Landing()),
		MapaPage:       []byte(MinistryPage(MapaOldPF, MapaPF, MapaPL)),
		HaciendaPage:   []byte(MinistryPage(HaciendaPF, TaxAgencyPF, TaxAgencyPL)),
		PresidencyPage: []byte(MinistryPage(PresidencyPF)),
		JusticePage:    []byte(MinistryPage(JusticePF)),
		SpacePage:      []byte(MinistryPage(SpacePF)),
		NationalPF:     National(HeaderPF, KeysPF(), pf...),
		NationalPL:     National(HeaderPL, KeysPL(), pl...),
		MapaPF:         Ministry(HeaderPF, KeysPF(), rowsOf(pf, "50244")...),
		MapaPL:         Ministry(HeaderPL, KeysPL(), rowsOf(pl, "50244")...),
		HaciendaPF:     Ministry(HeaderPF, KeysPF(), rowsOf(pf, "52500")...),
		TaxAgencyPF:    Ministry(HeaderPF, KeysPF(), rowsOf(pf, "44")...),
		TaxAgencyPL: Workbook(Sheet{Name: "octubre", Rows: append([][]any{{"Unidad:", "AEAT"}, {"F.Vigencia:", SnapshotSerial},
			{"F.Extracción:", SnapshotSerial}, HeaderPL}, rowsOf(pl, "44")...)}),
		PresidencyPF: Ministry(HeaderPF, KeysPF(), pf[6], pf[7]),
		JusticePF:    Ministry(HeaderPF, KeysPF(), pf[5]),
		SpacePF:      Ministry(HeaderPF, KeysPF(), PF("60001", "28", "9000001", "ASTRONAUTA", "28", 1, "A1", "V")),
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.Serve))
	t.Cleanup(s.Close)
	return s
}

// SetBody replaces one file. A nil body removes it.
func (s *Server) SetBody(path string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies[path] = body
}

// SetBefore replaces Before while the server is running.
func (s *Server) SetBefore(f func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Before = f
}

// Paths returns the requested paths in order.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// Serve answers one request.
func (s *Server) Serve(w http.ResponseWriter, r *http.Request) {
	s.Hits.Add(1)
	path := r.URL.EscapedPath()
	s.mu.Lock()
	before, body := s.Before, s.bodies[path]
	s.paths = append(s.paths, path)
	s.mu.Unlock()
	if before != nil && before(w, r) {
		return
	}
	if body == nil || r.Method != http.MethodGet || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(path, ".xlsx") {
		w.Header().Set("Last-Modified", LastModified)
		w.Header().Set("ETag", ETag)
		if r.Header.Get("If-None-Match") == ETag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	_, _ = w.Write(body)
}
