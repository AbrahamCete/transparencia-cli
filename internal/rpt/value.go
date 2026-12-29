package rpt

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var decimalText = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// decimalNumber reads the number syntax of spreadsheets. ParseFloat alone also accepts
// hexadecimal numbers, underscores, and names such as "Inf".
func decimalNumber(s string) (float64, bool) {
	if !decimalText.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// parseAmount reads a number of euros rounded to cents. National files store values such as
// 20090.560000000001.
func parseAmount(c cell) (float64, bool) {
	f, ok := decimalNumber(strings.TrimSpace(c.text))
	if !ok || c.kind == cellOther || f < 0 || f > 1e9 {
		return 0, false
	}
	return math.Round(f*100) / 100, true
}

// parseLevel reads a "nivel de complemento de destino", which goes from 1 to 30. The
// workbooks store it as text.
func parseLevel(c cell) (int, bool) {
	s := strings.TrimSpace(c.text)
	if c.kind == cellOther || len(s) > 2 || !isAllASCIIDigits(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1 && n <= MaxLevel
}

// parseDate reads an Excel serial date in the 1900 system (national workbooks) or a
// dd/mm/yyyy text (ministry workbooks) as yyyy-mm-dd.
func parseDate(c cell) (string, bool) {
	raw := strings.TrimSpace(c.text)
	switch c.kind {
	case cellText:
		t, err := time.Parse("02/01/2006", raw)
		return t.Format(time.DateOnly), err == nil && t.Year() >= 2000 && t.Year() < 2100
	case cellNumber:
		f, ok := decimalNumber(raw)
		if !ok || f < 36526 || f >= 73051 { // 2000 to 2099
			return "", false
		}
		return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(f)).Format(time.DateOnly), true
	}
	return "", false
}
