package portal

import (
	"strings"
	"unicode"
)

// latinFold maps the lowercase letters of Latin-1, Latin Extended-A, and Romanian to
// unmarked ones. Some of them, such as ł, have no canonical decomposition.
var latinFold = func() *strings.Replacer {
	pairs := []string{"·", ""} // Catalan "col·laboració"
	for _, row := range []string{
		"a àáâãäåāăą", "c çćĉċč", "d ðďđ", "e èéêëēĕėęě", "g ĝğġģ", "h ĥħ", "i ìíîïĩīĭįı", "j ĵ",
		"k ķĸ", "l ĺļľŀł", "n ñńņňŋ", "o òóôõöøōŏő", "r ŕŗř", "s śŝşšſș", "t ţťŧț", "u ùúûüũūŭůűų",
		"w ŵ", "y ýÿŷ", "z źżž", "ae æ", "ij ĳ", "n ŉ", "oe œ", "ss ß", "th þ",
	} {
		plain, letters, _ := strings.Cut(row, " ")
		for _, l := range letters {
			pairs = append(pairs, string(l), plain)
		}
	}
	return strings.NewReplacer(pairs...)
}()

// foldAccents lowercases s and removes Latin diacritics, precomposed or combining.
func foldAccents(s string) string {
	return latinFold.Replace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s))
}

// foldWords splits s into lowercase words without accents or punctuation.
func foldWords(s string) []string {
	return strings.FieldsFunc(foldAccents(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// foldText joins the folded words with single spaces.
func foldText(s string) string { return strings.Join(foldWords(s), " ") }

// containsWords reports whether every word occurs as a whole word in one of the texts.
func containsWords(words []string, texts ...string) bool {
	if len(words) == 0 {
		return true
	}
	present := map[string]bool{}
	for _, t := range texts {
		for _, w := range foldWords(t) {
			present[w] = true
		}
	}
	for _, w := range words {
		if !present[w] {
			return false
		}
	}
	return true
}
