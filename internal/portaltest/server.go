package portaltest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Portal categories.
const (
	Salaries       = "retribuciones_ind"
	Agreements     = "convenios"
	Authorisations = "autorizaciones_ind"
	Severance      = "indemnizaciones_ind"
)

// Paths of the portal.
const (
	SearchPath = "/servicios-buscador/buscar.htm"
	ExportPath = "/servicios-buscador/buscar/expTab.htm"
)

// Headers are the published column headers, including the typo in "Atividad".
var Headers = map[string][]any{
	Salaries:       {"Alto Cargo", "Organismo", "Ministerio", "Retribución (€)", "Año"},
	Agreements:     {"Título", "Ministerio", "Tipología", "Vigente"},
	Authorisations: {"Nombre", "Alto cargo", "Ministerio", "Fecha de cese", "Empresa / Atividad autorizada", "Fecha de autorización"},
	Severance:      {"Nombre", "Ministerio", "Cargo", "Fecha de cese", "Fecha inicio de percepción", "Fecha fin de percepción*", "Percepción mensual (€)", "Total percibido* (€)"},
}

// Department is one entry of the portal's ministry filter.
type Department struct{ Codes, Name string }

// Departments is a part of the live filter, with its spelling.
var Departments = []Department{
	{"I00000179", "Casa de S.M. el Rey"},
	{"EA0008567", "Presidencia del Gobierno"},
	{"E04585801,E05023901", "Ministerio de Asuntos Exteriores, Unión Europea y Cooperación"},
	{"E05071601", "Ministerio de Igualdad"},
	{"E00003801", "Ministerio del Interior"},
	{"E00004101,E04990401", "Ministerio de la Presidencia, Justicia y Relaciones con las Cortes"},
	{"E05024701,E05068001", "Ministerio para Transición Ecológica y Reto el Demográfico"},
}

// Record is one record. Hidden is text of the full document, which the portal's search finds
// although no column has it.
type Record struct {
	Cells  []any
	Code   string // DIR3 code of the department, or ""
	Year   string
	Past   bool // no longer active
	Hidden string
}

// Salary builds a pay record.
func Salary(post, ministry, code string, amount any, year int) Record {
	return Record{Cells: []any{post, ministry, ministry, amount, strconv.Itoa(year)}, Code: code, Year: strconv.Itoa(year)}
}

// Agreement builds an agreement record.
func Agreement(title, ministry, code string, active bool) Record {
	status := "No"
	if active {
		status = "Sí"
	}
	return Record{Cells: []any{title, ministry, "Convenio", status}, Code: code, Past: !active}
}

const (
	foreign  = "Ministerio de Asuntos Exteriores, Unión Europea y Cooperación"
	equality = "Ministerio de Igualdad"
	interior = "Ministerio del Interior"
)

// Totals of the default data.
const (
	SalaryTotal           = 2_406
	ForeignSalaryTotal    = 2_400
	InteriorActiveTotal   = 2_100
	EqualityActiveTotal   = 2
	AuthorisationTotal    = 3
	SeveranceTotal        = 2
	AgreementTotal        = InteriorActiveTotal + EqualityActiveTotal + 2
	ForeignSalariesIn2025 = 400
)

func defaultRecords() map[string][]Record {
	salaries := []Record{
		Salary("PRESIDENTE DEL GOBIERNO", "Presidencia del Gobierno", "EA0008567", Number("95943.96"), 2025),
		Salary("DIRECTOR DEL GABINETE (desde el 3 de agosto) (**) (*) 5T", "Presidencia del Gobierno", "EA0008567", Number("32980.01"), 2024),
		Salary("Ministra de Igualdad", equality, "E05071601", Number("83412.5"), 2025),
		Salary("Secretaria de Estado", equality, "E05071601", "nu", 2024),
		Salary("Director General de la Policía", interior, "E00003801", Number("0"), 2024),
		Salary("Cargo sin departamento actual", "Ministerio de Fomento", "", Number("70000"), 2015),
	}
	for i := range ForeignSalaryTotal {
		salaries = append(salaries, Salary(fmt.Sprintf("EMBAJADOR EN PAÍS %d", i), foreign, "E04585801", Number(strconv.Itoa(60_000+i)), 2025-i/ForeignSalariesIn2025))
	}
	agreements := []Record{
		Agreement("CONVENIO ENTRE EL MINISTERIO DE IGUALDAD Y LA COMUNIDAD AUTÓNOMA DE\r\nEXTREMADURA", equality, "E05071601", true),
		Agreement("CONVENIO CON LA UNIVERSIDAD DE MÁLAGA", equality, "E05071601", true),
		Agreement("CONVENIO DE 2015 CON EL AYUNTAMIENTO DE MARTOS", equality, "E05071601", false),
		Agreement("CONVENIO DE UN DEPARTAMENTO SUPRIMIDO", "Ministerio de Fomento", "", false),
	}
	for i := range InteriorActiveTotal {
		r := Agreement(fmt.Sprintf("CONVENIO DEL MINISTERIO DEL INTERIOR CON EL AYUNTAMIENTO %d", i), interior, "E00003801", true)
		switch {
		case i < 5:
			r.Cells[0] = fmt.Sprintf("CONVENIO DEL MINISTERIO DEL INTERIOR CON EL AYUNTAMIENTO DE MÁLAGA %d", i)
		case i < 8:
			r.Hidden = "malaga"
		}
		agreements = append(agreements, r)
	}
	return map[string][]Record{
		Salaries:   salaries,
		Agreements: agreements,
		Authorisations: {
			{Cells: []any{"EJEMPLO UNO, ANA", "S.E. DE COMUNICACION", "PRESIDENCIA DEL GOBIERNO", "04/12/2024", "Miembro del Consejo Asesor de Telefónica de España, S.A.U.", "25/02/2025"}, Code: "EA0008567"},
			{Cells: []any{"EJEMPLO DOS, LUIS", "DIRECTOR DE GABINETE", "INTERIOR", "18/06/2018", "TELEFONICA (REINGRESO)", "17/09/2018"}, Code: "E00003801"},
			{Cells: []any{"EJEMPLO TRES, EVA", "EMBAJADORA", "ASUNTOS EXTERIORES", "31/02/2025", "DOCENCIA", "03/02/2026"}, Code: "E05023901"},
		},
		Severance: {
			{Cells: []any{"Ejemplo Cuatro, Juan", "Presidencia del Gobierno", "Ex Director del Gabinete", "13/07/2021", "01/08/2021", "07/11/2021", Number("6910.89"), Number("22345.21")}, Code: "EA0008567"},
			{Cells: []any{"Ejemplo Cinco, Marta", "Ministerio de Economia y Competitividad", "Ex Presidenta", "15/12/2020", "16/12/2020", RawCell{"n", ""}, Number("10803.09"), Number("0.0")}},
		},
	}
}

// Server is a fake of the portal. It copies its silent behaviour: it cuts exports without
// notice, rounds the number of rows up to whole thousands, and ignores unknown parameters.
type Server struct {
	*httptest.Server
	Hits atomic.Int32
	// Before runs first; it returns true when it has answered the request.
	Before func(w http.ResponseWriter, r *http.Request) bool
	// Unindexed lists the categories whose text search ignores the published columns and finds
	// only hidden text. The live portal does that for salaries and authorisations.
	Unindexed map[string]bool
	// AccentSensitive makes the text search distinguish "león" from "leon". The live portal does
	// that for some words and not for others.
	AccentSensitive bool
	// Shuffle makes every export return its records in another order.
	Shuffle bool

	mu      sync.Mutex
	records map[string][]Record
	exports map[string][]byte
	asked   []int
}

var (
	shared      = sync.OnceValue(defaultRecords)
	exportCache sync.Map // compressing exports dominates short tests
)

// New starts a fake server.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{records: maps.Clone(shared()), exports: map[string][]byte{}, Unindexed: map[string]bool{Salaries: true, Authorisations: true}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// SetRecords replaces the records of a category.
func (s *Server) SetRecords(category string, records ...Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[category] = records
}

// SetExport replaces the body of every export of a category.
func (s *Server) SetExport(category string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exports[category] = body
}

// Asked returns the nResultados values of all exports so far.
func (s *Server) Asked() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// Export packs a workbook with the published sheet name into the outer ZIP file.
func Export(rows ...[]any) []byte { return Wrap(Workbook(Sheet{Name: "HOJA1", Rows: rows})) }

// Wrap puts an XLSX file into the outer ZIP file.
func Wrap(xlsx []byte) []byte {
	return Zip([]Part{{"1798236456853_Indemnizaciones tras cese_1.xlsx", string(xlsx)}})
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.Hits.Add(1)
	if s.Before != nil && s.Before(w, r) {
		return
	}
	switch r.URL.Path {
	case SearchPath:
		s.search(w, r)
	case ExportPath:
		s.export(w, r)
	default:
		http.NotFound(w, r)
	}
}

type jsonMap = map[string]any

// search answers like the live page. It ignores "anyo" unless the category is
// "retribuciones", exactly as the portal does.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	slug := q.Get("categoria")
	category := slug
	if slug == "retribuciones" {
		category = Salaries
	}
	scope := []string{}
	if v := q.Get("ente"); v != "" {
		scope = strings.Split(v, ",")
	}
	filters := jsonMap{"categorias": []string{category}, "ambito": jsonMap{"entes_raiz": scope}}
	if v := q.Get("historico"); v != "" {
		filters["historico"] = v
	}
	if v := q.Get("anyo"); v != "" && slug == "retribuciones" {
		filters["filtros_avanzados"] = []jsonMap{{"value2": nil, "type": nil, "value": v, "key": "anyo"}}
	}
	doc := jsonMap{"idioma_preferido": "es", "termino": nil, "filtros": filters, "orden": jsonMap{}}
	term, _ := base64.StdEncoding.DecodeString(q.Get("termino"))
	if len(term) > 0 {
		doc["termino"] = string(term)
	}
	raw, _ := json.Marshal(doc)
	matches, _ := s.selectRecords(raw)

	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><body><ul>")
	for _, d := range Departments {
		fmt.Fprintf(&b, "<li><label\n\tfor=\"departamento_seleccionado.%[1]s\"\n\tclass=\"fmf-label \"> <input\n\tid=\"departamento_seleccionado.%[1]s\"\n\ttype=\"checkbox\" name=\"%[1]s\"\n\tclass=\"fmf-field fmf-checkbox\" /><span\n\tclass=\"fmf-lbl-description\">%[2]s</span>\n</label></li>", d.Codes, d.Name)
	}
	count := ""
	if len(matches) > 0 {
		count = strconv.Itoa(len(matches))
	}
	fmt.Fprintf(&b, "</ul><h2 class=\"title\">\r\n\t\t%s Resultados encontrados\r\n", count)
	if len(term) > 0 {
		fmt.Fprintf(&b, "\tcon el t&eacute;rmino %s\r\n", html.EscapeString(string(term)))
	}
	b.WriteString("</h2>")
	if len(matches) == 0 {
		b.WriteString("<p>No se han encontrado resultados para la b&uacute;squeda\r\n</p>")
	} else {
		fmt.Fprintf(&b, `<a href="%s?claveDescripcion=Convenios y encomiendas&categoria=%s&inputEncode=%s&nResultados=%d"  id="descargarXlsx">Descargar</a>`, ExportPath, slug, base64.StdEncoding.EncodeToString(raw), len(matches))
	}
	b.WriteString("</body></html>")
	w.Header().Set("Content-Type", "text/html;charset=UTF-8")
	http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "x"})
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, err := strconv.Atoi(q.Get("nResultados"))
	raw, decodeErr := base64.StdEncoding.DecodeString(q.Get("inputEncode"))
	s.mu.Lock()
	s.asked = append(s.asked, n)
	turn := len(s.asked)
	override := s.exports[q.Get("categoria")]
	s.mu.Unlock()
	if err != nil || decodeErr != nil || n > 2000 {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("Se ha superado el numero de registros maximos en la peticion"))
		return
	}
	w.Header().Set("Content-Type", "application/zip;charset=UTF-8")
	if override != nil {
		_, _ = w.Write(override)
		return
	}
	matches, category := s.selectRecords(raw)
	if s.Shuffle {
		rand.New(rand.NewPCG(uint64(turn), 0)).Shuffle(len(matches), func(i, j int) { matches[i], matches[j] = matches[j], matches[i] })
	}
	matches = matches[:min(len(matches), (n+999)/1000*1000)]
	rows := [][]any{Headers[category]}
	for _, m := range matches {
		rows = append(rows, m.Cells)
	}
	key := sha256.Sum256(fmt.Append(nil, rows))
	body, ok := exportCache.Load(key)
	if !ok {
		body = Export(rows...)
		exportCache.Store(key, body)
	}
	_, _ = w.Write(body.([]byte))
}

func (s *Server) selectRecords(raw []byte) ([]Record, string) {
	var f struct {
		Term    string `json:"termino"`
		Filters struct {
			Categories []string `json:"categorias"`
			Historic   string   `json:"historico"`
			Scope      struct {
				Roots []string `json:"entes_raiz"`
			} `json:"ambito"`
			Advanced []struct{ Key, Value string } `json:"filtros_avanzados"`
		} `json:"filtros"`
	}
	if json.Unmarshal(raw, &f) != nil || len(f.Filters.Categories) != 1 {
		return nil, ""
	}
	category := f.Filters.Categories[0]
	s.mu.Lock()
	records := s.records[category]
	s.mu.Unlock()
	normal := plain
	if s.AccentSensitive {
		normal = strings.ToLower
	}
	terms := strings.Fields(normal(f.Term))
	var out []Record
	for _, r := range records {
		if len(f.Filters.Scope.Roots) > 0 && !slices.Contains(f.Filters.Scope.Roots, r.Code) ||
			f.Filters.Historic != "" && f.Filters.Historic != strconv.FormatBool(r.Past) ||
			len(f.Filters.Advanced) > 0 && (f.Filters.Advanced[0].Key != "anyo" || f.Filters.Advanced[0].Value != r.Year) {
			continue
		}
		if len(terms) > 0 {
			text := r.Hidden
			if !s.Unindexed[category] {
				text += " " + fmt.Sprintln(r.Cells...)
			}
			words := strings.Fields(normal(text))
			if !slices.ContainsFunc(terms, func(t string) bool { return slices.Contains(words, t) }) { // OR, like the portal
				continue
			}
		}
		out = append(out, r)
	}
	return out, category
}

func plain(s string) string {
	return strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u").Replace(strings.ToLower(s))
}
