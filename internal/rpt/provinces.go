package rpt

import "strings"

// province has the code that the workbooks use, which is the INE code or 60 for posts
// abroad. The published names vary between rows ("ARABA/ALABA"), so breakdowns use these.
type province struct {
	code, name string
	aliases    []string
}

var provinces = []province{
	{"01", "Araba/Álava", []string{"Araba", "Álava"}}, {"02", "Albacete", nil}, {"03", "Alicante/Alacant", []string{"Alicante", "Alacant"}},
	{"04", "Almería", nil}, {"05", "Ávila", nil}, {"06", "Badajoz", nil}, {"07", "Illes Balears", []string{"Balears", "Baleares", "Islas Baleares"}},
	{"08", "Barcelona", nil}, {"09", "Burgos", nil}, {"10", "Cáceres", nil}, {"11", "Cádiz", nil},
	{"12", "Castellón/Castelló", []string{"Castellón", "Castelló"}}, {"13", "Ciudad Real", nil}, {"14", "Córdoba", nil},
	{"15", "A Coruña", []string{"Coruña", "La Coruña"}}, {"16", "Cuenca", nil}, {"17", "Girona", []string{"Gerona"}}, {"18", "Granada", nil},
	{"19", "Guadalajara", nil}, {"20", "Gipuzkoa", []string{"Guipúzcoa"}}, {"21", "Huelva", nil}, {"22", "Huesca", nil}, {"23", "Jaén", nil},
	{"24", "León", nil}, {"25", "Lleida", []string{"Lérida"}}, {"26", "La Rioja", []string{"Rioja"}}, {"27", "Lugo", nil},
	{"28", "Madrid", nil}, {"29", "Málaga", nil}, {"30", "Murcia", nil}, {"31", "Navarra", []string{"Nafarroa"}}, {"32", "Ourense", []string{"Orense"}},
	{"33", "Asturias", nil}, {"34", "Palencia", nil}, {"35", "Las Palmas", []string{"Palmas"}}, {"36", "Pontevedra", nil}, {"37", "Salamanca", nil},
	{"38", "Santa Cruz de Tenerife", []string{"S. C. Tenerife", "Tenerife"}}, {"39", "Cantabria", nil}, {"40", "Segovia", nil}, {"41", "Sevilla", nil},
	{"42", "Soria", nil}, {"43", "Tarragona", nil}, {"44", "Teruel", nil}, {"45", "Toledo", nil}, {"46", "Valencia/València", []string{"Valencia", "València"}},
	{"47", "Valladolid", nil}, {"48", "Bizkaia", []string{"Vizcaya"}}, {"49", "Zamora", nil}, {"50", "Zaragoza", nil}, {"51", "Ceuta", nil}, {"52", "Melilla", nil},
	{"60", "Extranjero", []string{"Abroad"}},
}

func provinceByCode(code string) (province, bool) {
	for _, p := range provinces {
		if p.code == code {
			return p, true
		}
	}
	return province{}, false
}

// findProvince accepts a two-digit code or a name.
func findProvince(s string) (province, bool) {
	if p, ok := provinceByCode(strings.TrimSpace(s)); ok {
		return p, true
	}
	want := foldText(s)
	for _, p := range provinces {
		if foldText(p.name) == want {
			return p, true
		}
		for _, alias := range p.aliases {
			if foldText(alias) == want {
				return p, true
			}
		}
	}
	return province{}, false
}
