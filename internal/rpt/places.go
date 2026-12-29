package rpt

import (
	"fmt"
	"slices"
	"strings"
)

// place is a province or a capital that has a Castilian and a co-official name. The workbooks
// mostly use the official one, so "Gerona" alone would find nothing.
type place struct {
	province string
	names    []string // folded
	city     bool
}

var placeNames = []place{
	{"01", []string{"alava", "araba"}, false},
	{"01", []string{"vitoria", "gasteiz"}, true},
	{"03", []string{"alicante", "alacant"}, false},
	{"07", []string{"islas baleares", "illes balears", "baleares", "balears"}, false},
	{"12", []string{"castellon", "castello"}, false},
	{"15", []string{"la coruna", "a coruna", "coruna"}, false},
	{"17", []string{"gerona", "girona"}, false},
	{"20", []string{"guipuzcoa", "gipuzkoa"}, false},
	{"20", []string{"san sebastian", "donostia"}, true},
	{"25", []string{"lerida", "lleida"}, false},
	{"31", []string{"navarra", "nafarroa"}, false},
	{"31", []string{"pamplona", "iruna"}, true},
	{"32", []string{"orense", "ourense"}, false},
	{"48", []string{"vizcaya", "bizkaia"}, false},
	{"48", []string{"bilbao", "bilbo"}, true},
}

// queryTerm is one word of a query, or one place name of several words. A row satisfies it
// with every word as typed, or with another name of the place. Such a name only counts for
// units of that province: "Donostia" must not find San Sebastián de los Reyes in Madrid.
type queryTerm struct {
	words []string
	place *place
}

// splitQuery finds the place names in the words of a folded query.
func splitQuery(folded string) []queryTerm {
	words := strings.Fields(folded)
	var terms []queryTerm
	for len(words) > 0 {
		term := queryTerm{words: words[:1]}
		for i := range placeNames {
			p := &placeNames[i]
			for _, name := range p.names {
				parts := strings.Fields(name)
				n := len(parts)
				if len(words) < n || !slices.Equal(words[:n], parts) || term.place != nil && n <= len(term.words) {
					continue
				}
				if p.city && len(words) > n && words[n] == "de" {
					continue // another town, such as "San Sebastián de los Reyes"
				}
				term = queryTerm{words: words[:n], place: p}
			}
		}
		terms = append(terms, term)
		words = words[len(term.words):]
	}
	return terms
}

// containsPhrase reports whether folded has the phrase as whole words.
func containsPhrase(folded, phrase string) bool {
	for start := 0; ; {
		i := strings.Index(folded[start:], phrase)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(phrase)
		if (i == 0 || folded[i-1] == ' ') && (end == len(folded) || folded[end] == ' ') {
			return true
		}
		start = end
	}
}

// placeWarnings explains the place names of a search without a province filter.
func placeWarnings(q SearchQuery, terms []queryTerm) []Warning {
	if q.Province != "" {
		return nil
	}
	var out []Warning
	var seen []string
	for _, t := range terms {
		if t.place == nil || slices.Contains(seen, t.place.province) {
			continue
		}
		seen = append(seen, t.place.province)
		p, _ := provinceByCode(t.place.province)
		option := p.name
		if strings.Contains(option, " ") {
			option = `"` + option + `"`
		}
		out = append(out, Warning{"place_name_in_query", fmt.Sprintf("The query names a place in the province %s. A query only finds posts whose title, unit, directive centre, or locality has that name or, within the province, its other official or Castilian name. To get every post of the province, use the province filter instead (--province %s).", p.name, option)})
	}
	return out
}
