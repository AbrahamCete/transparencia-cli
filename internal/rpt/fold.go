package rpt

import (
	"strings"
	"unicode"
)

var latinFold = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c", "·", "",
)

// foldAccents lowercases s and removes Latin diacritics, precomposed or combining.
func foldAccents(s string) string {
	return latinFold.Replace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s))
}

// foldText also turns punctuation into single spaces, so that "Castilla - La Mancha" and
// "castilla la mancha" compare equal.
func foldText(s string) string {
	return strings.Join(strings.FieldsFunc(foldAccents(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}
