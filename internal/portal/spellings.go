package portal

import (
	"slices"
	"strings"
	"unicode"
)

// queryWord is one word of a query.
type queryWord struct {
	folded string // for the exact check of the exported rows
	// spellings are the forms for the portal's own search, which distinguishes accents in some
	// words: "leon" and "león" find different agreements.
	spellings []string
}

// term asks the portal for the records with any of the spellings, because its search joins
// words with OR. One search returns every record once. Two exports could not be merged as
// exactly: agreements have no identifier, and different ones can have equal columns.
func (w queryWord) term() string { return strings.Join(w.spellings, " ") }

// queryWords splits s like foldWords, but keeps the accents for the portal.
func queryWords(s string) []queryWord {
	var out []queryWord
	for _, typed := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r) && r != '·'
	}) {
		folded := foldText(typed)
		if folded == "" {
			continue
		}
		w := queryWord{folded: folded}
		for _, spelling := range []string{composeAccents.Replace(strings.ToLower(typed)), accentedPlaces[folded]} {
			if spelling != "" && spelling != folded && !slices.Contains(w.spellings, spelling) {
				w.spellings = append(w.spellings, spelling)
			}
		}
		w.spellings = append(w.spellings, folded)
		out = append(out, w)
	}
	return out
}

// composeAccents joins letters with a combining accent, as some systems type them. The portal
// does not take "león" in that form for the same word.
var composeAccents = strings.NewReplacer(
	"a\u0301", "á", "e\u0301", "é", "i\u0301", "í", "o\u0301", "ó", "u\u0301", "ú",
	"a\u0300", "à", "e\u0300", "è", "i\u0300", "ì", "o\u0300", "ò", "u\u0300", "ù",
	"a\u0308", "ä", "e\u0308", "ë", "i\u0308", "ï", "o\u0308", "ö", "u\u0308", "ü",
	"a\u0302", "â", "e\u0302", "ê", "i\u0302", "î", "o\u0302", "ô", "u\u0302", "û",
	"a\u0303", "ã", "o\u0303", "õ", "n\u0303", "ñ", "c\u0327", "ç",
)

// accentedPlaces has the accented form of Spanish place names that are often typed without
// it. The accents of other words cannot be guessed, so a warning mentions them.
var accentedPlaces = func() map[string]string {
	out := map[string]string{}
	for _, name := range strings.Fields("álava almería andalucía aragón ávila cáceres cádiz castellón castelló cataluña córdoba coruña " +
		"españa gijón guipúzcoa jaén león lérida logroño málaga mérida") {
		out[foldText(name)] = name
	}
	return out
}()
