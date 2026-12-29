package rpt

import (
	"fmt"
	"slices"
	"strings"
)

// body is an employer of the "Minis." column: a ministry, an agency, or an authority. The
// table only routes a query to the portal pages that have its workbooks. The rows of those
// workbooks decide what is returned, and a body that has moved is read from the national
// workbooks instead. Code 48 (one post in October 2026) is absent on purpose: the ministry
// workbooks publish that post with another code.
type body struct {
	code     string
	name     string
	aliases  []string
	pages    []string // portal pages, without "rpt-"
	ministry bool
	files    []string // codes of other bodies' workbooks that also hold posts of this one
}

var bodies = []body{
	{code: "50244", name: "Ministerio de Agricultura, Pesca y Alimentación", aliases: []string{"MAPA"}, pages: []string{"mapa"}, ministry: true},
	{code: "50239", name: "Ministerio de Asuntos Exteriores, Unión Europea y Cooperación", aliases: []string{"MAUC", "MAEC"}, pages: []string{"mauc"}, ministry: true},
	{code: "52363", name: "Ministerio de Ciencia, Innovación y Universidades", aliases: []string{"MCNU", "MICIU"}, pages: []string{"mcnu"}, ministry: true},
	{code: "52342", name: "Ministerio de Cultura", aliases: []string{"MCLT"}, pages: []string{"mclt"}, ministry: true},
	{code: "33", name: "Ministerio de Defensa", aliases: []string{"MDEF"}, pages: []string{"mdef"}, ministry: true},
	{code: "52357", name: "Ministerio de Derechos Sociales, Consumo y Agenda 2030", aliases: []string{"MDCA"}, pages: []string{"mdca"}, ministry: true},
	{code: "52348", name: "Ministerio de Economía, Comercio y Empresa", aliases: []string{"MECM", "MINECO"}, pages: []string{"mecm"}, ministry: true},
	{code: "52303", name: "Ministerio de Educación, Formación Profesional y Deportes", aliases: []string{"MEFD"}, pages: []string{"mefd"}, ministry: true},
	{code: "52500", name: "Ministerio de Hacienda", aliases: []string{"MHAC"}, pages: []string{"mhac"}, ministry: true},
	{code: "50716", name: "Ministerio de Igualdad", aliases: []string{"MIGD"}, pages: []string{"migd"}, ministry: true},
	{code: "50725", name: "Ministerio de Inclusión, Seguridad Social y Migraciones", aliases: []string{"MISM"}, pages: []string{"mism"}, ministry: true},
	{code: "52315", name: "Ministerio de Industria y Turismo", aliases: []string{"MITU"}, pages: []string{"mitu"}, ministry: true},
	{code: "38", name: "Ministerio del Interior", aliases: []string{"MINT"}, pages: []string{"mint"}, ministry: true},
	{code: "52378", name: "Ministerio de Juventud e Infancia", aliases: []string{"MJUI"}, pages: []string{"mjui"}, ministry: true},
	{code: "52327", name: "Ministerio de Política Territorial y Memoria Democrática", aliases: []string{"MTMD"}, pages: []string{"mtmd"}, ministry: true},
	{code: "52286", name: "Ministerio de la Presidencia, Justicia y Relaciones con las Cortes", aliases: []string{"MPJC"}, pages: []string{"mpjc", "pg"}, ministry: true},
	{code: "50701", name: "Ministerio de Sanidad", aliases: []string{"MSND"}, pages: []string{"msnd"}, ministry: true},
	{code: "50665", name: "Ministerio de Trabajo y Economía Social", aliases: []string{"MTES"}, pages: []string{"mtes"}, ministry: true},
	{code: "52517", name: "Ministerio para la Transformación Digital y de la Función Pública", aliases: []string{"MTDF"}, pages: []string{"mtdf"}, ministry: true},
	{code: "50680", name: "Ministerio para la Transición Ecológica y el Reto Demográfico", aliases: []string{"MTED", "MITECO"}, pages: []string{"mted"}, ministry: true},
	{code: "52297", name: "Ministerio de Transportes y Movilidad Sostenible", aliases: []string{"MTRM"}, pages: []string{"mtrm"}, ministry: true},
	{code: "52336", name: "Ministerio de Vivienda y Agenda Urbana", aliases: []string{"MVAU", "MIVAU"}, pages: []string{"mvau"}, ministry: true},
	{code: "31683", name: "Presidencia del Gobierno", aliases: []string{"PG"}, pages: []string{"pg"}, files: []string{"52286"}},

	{code: "44", name: "Agencia Estatal de Administración Tributaria", aliases: []string{"AEAT", "Agencia Tributaria"}, pages: []string{"mhac"}},
	{code: "47811", name: "Consejo Superior de Investigaciones Científicas", aliases: []string{"CSIC"}, pages: []string{"mcnu"}},
	{code: "48150", name: "Agencia Estatal de Meteorología", aliases: []string{"AEMET"}, pages: []string{"mted"}},
	{code: "52838", name: "Agencia Estatal de Administración Digital", aliases: []string{"AEAD"}, pages: []string{"mtdf"}},
	{code: "49194", name: "Agencia Española de Medicamentos y Productos Sanitarios", aliases: []string{"AEMPS"}, pages: []string{"msnd"}},
	{code: "48656", name: "Agencia Estatal de Seguridad Aérea", aliases: []string{"AESA"}, pages: []string{"mtrm"}},
	{code: "47681", name: "Agencia Española de Cooperación Internacional para el Desarrollo", aliases: []string{"AECID"}, pages: []string{"mauc"}},
	{code: "1303", name: "Trabajo Penitenciario y Formación para el Empleo", aliases: []string{"TPFE"}, pages: []string{"mint"}},
	{code: "43", name: "Consejo de Seguridad Nuclear", aliases: []string{"CSN"}, pages: []string{"csn"}},
	{code: "1450", name: "Consejo de Administración del Patrimonio Nacional", aliases: []string{"CAPN", "Patrimonio Nacional"}, pages: []string{"mpjc"}},
	{code: "49572", name: "Comisión Nacional de los Mercados y la Competencia", aliases: []string{"CNMC"}, pages: []string{"cnmc"}},
	{code: "49849", name: "Agencia Estatal de Investigación", aliases: []string{"AEI"}, pages: []string{"mcnu"}},
	{code: "1451", name: "Agencia Española de Protección de Datos", aliases: []string{"AEPD"}, pages: []string{"aepd"}},
	{code: "49789", name: "Agencia Estatal de Seguridad Ferroviaria", aliases: []string{"AESF"}, pages: []string{"mtrm"}},
	{code: "1238", name: "Museo Nacional Centro de Arte Reina Sofía", aliases: []string{"MNCARS", "Reina Sofía"}, pages: []string{"mclt"}},
	{code: "32", name: "Casa de Su Majestad el Rey", aliases: []string{"Casa Real"}, pages: []string{"mpjc"}},
	{code: "47610", name: "Agencia Estatal Boletín Oficial del Estado", aliases: []string{"BOE"}, pages: []string{"mpjc"}},
	{code: "49722", name: "Autoridad Independiente de Responsabilidad Fiscal", aliases: []string{"AIREF"}, pages: []string{"airef"}},
	{code: "53025", name: "Autoridad Administrativa Independiente para la Investigación Técnica de Accidentes e Incidentes ferroviarios, marítimos y de aviación civil", aliases: []string{"AITAT"}, pages: []string{"aitat"}},
	{code: "52158", name: "Agencia Espacial Española", aliases: []string{"AEE"}, pages: []string{"mcnu"}},
	{code: "49779", name: "Consejo de Transparencia y Buen Gobierno", aliases: []string{"CTBG"}, pages: []string{"ctbg"}},
	{code: "52269", name: "Agencia Española de Supervisión de Inteligencia Artificial", aliases: []string{"AESIA"}, pages: []string{"mtdf"}},
	{code: "47892", name: "Agencia Estatal Comisión Española para la Lucha Antidopaje en el Deporte", aliases: []string{"CELAD"}, pages: []string{"mefd"}},
	{code: "52750", name: "Autoridad Independiente de Protección del Informante", aliases: []string{"AIPI"}, pages: []string{"aipi"}},
	{code: "53007", name: "Agencia Estatal de Evaluación de Políticas Públicas", pages: []string{"mecm"}},
	{code: "53154", name: "Autoridad Independiente para la Igualdad de Trato y la no Discriminación", aliases: []string{"AINODI"}, pages: []string{"ainodi"}},
	{code: "39", name: "Ministerio de Justicia (posts not yet reassigned)", pages: []string{"mpjc"}},
}

func bodyByCode(code string) *body {
	for i := range bodies {
		if bodies[i].code == code {
			return &bodies[i]
		}
	}
	return nil
}

// emptyWords do not distinguish one body from another.
var emptyWords = strings.Fields("ministerio de del la las el los y e a para en su al por con")

func significantWords(s string) []string {
	return slices.DeleteFunc(strings.Fields(foldText(s)), func(w string) bool { return slices.Contains(emptyWords, w) })
}

// matchesWords reports whether every word starts a word of the folded text.
func matchesWords(words []string, folded string) bool {
	for _, w := range words {
		if !strings.HasPrefix(folded, w) && !strings.Contains(folded, " "+w) {
			return false
		}
	}
	return true
}

// findBody resolves an acronym or part of a name. It returns nil when nothing matches and
// a ValidationError when several bodies do. Ministries win over other bodies.
func findBody(s string) (*body, error) {
	want := foldText(s)
	var found, ministries []*body
	words := significantWords(s)
	for i := range bodies {
		b := &bodies[i]
		if foldText(b.name) == want || slices.ContainsFunc(b.aliases, func(a string) bool { return foldText(a) == want }) {
			return b, nil
		}
		if matchesWords(words, foldText(b.name)) {
			found = append(found, b)
			if b.ministry {
				ministries = append(ministries, b)
			}
		}
	}
	if len(ministries) == 1 {
		return ministries[0], nil
	}
	if len(ministries) > 1 {
		found = ministries
	}
	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		return found[0], nil
	}
	names := make([]string, 0, 6)
	for _, b := range found[:min(len(found), 6)] {
		names = append(names, b.code+" "+b.name)
	}
	return nil, &ValidationError{Message: fmt.Sprintf("ministry matches %d bodies; use a code, for example: %s", len(found), strings.Join(names, "; "))}
}
