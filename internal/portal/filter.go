package portal

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// selection is the part of a query that the portal applies itself.
type selection struct {
	cat    *category
	codes  []string // DIR3 codes of one ministry
	year   int
	active *bool
	term   string
}

// historic returns the value of the portal's "historico" filter, which is the opposite of
// active.
func (s selection) historic() *string {
	if s.active == nil {
		return nil
	}
	v := strconv.FormatBool(!*s.active)
	return &v
}

// advancedFilter is one of the filters that the portal defines per category.
type advancedFilter struct {
	Value2 *string `json:"value2"`
	Type   *string `json:"type"`
	Value  string  `json:"value"`
	Key    string  `json:"key"`
}

// exportFilter is the JSON document of the export link.
type exportFilter struct {
	Preferences struct{}      `json:"preferencias"`
	Language    string        `json:"idioma_preferido"`
	Term        *string       `json:"termino"`
	Filters     filterDetails `json:"filtros"`
	// Order decides which rows an incomplete export contains.
	Order json.RawMessage `json:"orden"`
}

type filterDetails struct {
	From       *string  `json:"fecha_desde"`
	Kind       []string `json:"tipo"`
	Categories []string `json:"categorias"`
	Languages  []string `json:"idioma"`
	Source     *string  `json:"source"`
	To         *string  `json:"fecha_hasta"`
	Tags       []string `json:"tags"`
	Geo        struct {
		Lng *float64 `json:"lng"`
		Lat *float64 `json:"lat"`
	} `json:"geo"`
	Rank  []string `json:"rango"`
	Scope struct {
		Provinces    []string `json:"provincias"`
		Regions      []string `json:"comunidades_autonomas"`
		EntityTypes  []string `json:"tipos_entes"`
		Entities     []string `json:"entes"`
		RootEntities []string `json:"entes_raiz"`
	} `json:"ambito"`
	Subjects   []string         `json:"areas_tematicas"`
	Ministries []string         `json:"ministerio"`
	Historic   *string          `json:"historico,omitempty"`
	Advanced   []advancedFilter `json:"filtros_avanzados,omitempty"`
}

func (s selection) exportFilter() exportFilter {
	f := exportFilter{Language: "es", Order: json.RawMessage(s.cat.order)}
	if s.term != "" {
		f.Term = &s.term
	}
	d := &f.Filters
	none := []string{} // the portal sends empty lists, never null
	d.Kind, d.Languages, d.Tags, d.Rank, d.Subjects, d.Ministries = none, none, none, none, none, none
	d.Scope.Provinces, d.Scope.Regions, d.Scope.EntityTypes, d.Scope.Entities = none, none, none, none
	d.Scope.RootEntities = append(none, s.codes...)
	d.Categories = []string{s.cat.portal}
	d.Historic = s.historic()
	if s.year != 0 {
		d.Advanced = []advancedFilter{{Key: "anyo", Value: strconv.Itoa(s.year)}}
	}
	return f
}

const (
	searchPath = "/servicios-buscador/buscar.htm"
	exportPath = "/servicios-buscador/buscar/expTab.htm"
)

// pagePath returns the search page of the selection.
func (s selection) pagePath() string {
	v := url.Values{"categoria": {s.cat.slug}}
	if len(s.codes) > 0 {
		v.Set("ente", strings.Join(s.codes, ","))
	}
	if s.year != 0 {
		v.Set("anyo", strconv.Itoa(s.year))
	}
	if h := s.historic(); h != nil {
		v.Set("historico", *h)
	}
	if s.term != "" {
		v.Set("termino", base64.StdEncoding.EncodeToString([]byte(s.term)))
	}
	return searchPath + "?" + v.Encode()
}

// exportPath returns the export of the selection with at most ExportCap rows. The server
// trusts this number and never says that rows are missing.
func (s selection) exportPath(total int) (string, error) {
	raw, err := json.Marshal(s.exportFilter())
	if err != nil {
		return "", err
	}
	return exportPath + "?" + url.Values{
		"claveDescripcion": {s.cat.title},
		"categoria":        {s.cat.portal},
		"inputEncode":      {base64.StdEncoding.EncodeToString(raw)},
		"nResultados":      {strconv.Itoa(min(total, ExportCap))},
	}.Encode(), nil
}

// appliedTo reports whether an encoded filter, taken from the search page, has exactly the
// restrictions of the selection. The portal silently ignores parameters that it does not
// know, and its total would then belong to other data.
func (s selection) appliedTo(encoded string) bool {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return false
	}
	var got exportFilter
	if json.Unmarshal(raw, &got) != nil {
		return false
	}
	want := s.exportFilter()
	equal := func(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return equal(got.Term, want.Term) && equal(got.Filters.Historic, want.Filters.Historic) &&
		got.Filters.From == nil && got.Filters.To == nil &&
		slices.Equal(got.Filters.Categories, want.Filters.Categories) &&
		slices.Equal(got.Filters.Scope.RootEntities, want.Filters.Scope.RootEntities) &&
		slices.EqualFunc(got.Filters.Advanced, want.Filters.Advanced, func(a, b advancedFilter) bool {
			return a.Key == b.Key && a.Value == b.Value && a.Value2 == nil
		})
}
