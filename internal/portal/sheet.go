package portal

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	exportSheet     = "HOJA1"
	maxPreambleRows = 20
	maxHeaderBytes  = 1 << 10 // longer texts are never compared with the headers
)

// column identifies one table column by its header, never by its letter.
type column struct {
	key     string
	unit    string   // text that the parentheses of the header must contain, or ""
	headers []string // accepted normalized headers
}

// normalizeHeader folds case and accents and removes whitespace, the asterisks of footnotes,
// and the unit in parentheses.
func normalizeHeader(s string) (name, unit string) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '*' {
			return -1
		}
		return r
	}, foldAccents(s))
	name, unit, _ = strings.Cut(s, "(")
	return name, unit
}

// table is one sheet while it is read.
type table struct {
	index      map[string]int
	unreadable int // cells that do not contain the expected figure or date
}

// tableRow gives typed access to the cells of one row.
type tableRow struct {
	t     *table
	cells []cell
}

// readTable streams the non-empty rows below the header of the export sheet to visit.
func readTable(ctx context.Context, wb *workbook, shared []string, columns []column, visit func(tableRow) error) (*table, error) {
	t := &table{}
	seen := 0
	err := wb.rows(ctx, exportSheet, shared, func(cells []cell) (err error) {
		switch {
		case !slices.ContainsFunc(cells, func(c cell) bool { return c.kind != cellEmpty }):
			return nil
		case t.index != nil:
			return visit(tableRow{t, cells})
		}
		if seen++; seen > maxPreambleRows {
			return errStop
		}
		t.index, err = findHeader(columns, cells)
		return err
	})
	if err == nil && t.index == nil {
		err = formatErrorf("sheet %s has no recognizable header", exportSheet)
	}
	return t, err
}

// findHeader returns the column index if cells is the header row, which is a row with at
// least two of the columns.
func findHeader(columns []column, cells []cell) (map[string]int, error) {
	type header struct {
		col  int
		unit string
	}
	found := map[string][]header{}
	for i, c := range cells {
		if c.kind == cellText && len(c.text) <= maxHeaderBytes {
			name, unit := normalizeHeader(c.text)
			found[name] = append(found[name], header{i, unit})
		}
	}
	index := map[string]int{}
	var missing, wrong []string
	for _, c := range columns {
		var matches []header
		for _, name := range c.headers {
			matches = append(matches, found[name]...)
		}
		switch {
		case len(matches) == 0:
			missing = append(missing, c.key)
		case len(matches) > 1 || !strings.Contains(matches[0].unit, c.unit):
			wrong = append(wrong, c.key)
		default:
			index[c.key] = matches[0].col
		}
	}
	switch {
	case len(index) < 2:
		return nil, nil
	case len(wrong) > 0:
		return nil, formatErrorf("columns are duplicated or have another unit: %s", strings.Join(wrong, ", "))
	case len(missing) > 0:
		return nil, formatErrorf("the sheet lacks the columns: %s", strings.Join(missing, ", "))
	}
	return index, nil
}

func (r tableRow) cell(key string) cell {
	if i, ok := r.t.index[key]; ok && i < len(r.cells) {
		return r.cells[i]
	}
	return cell{}
}

// text returns a text with single spaces, or nil if it is missing. Titles contain line
// breaks.
func (r tableRow) text(key string) *string {
	c := r.cell(key)
	if c.kind != cellText && c.kind != cellNumber {
		return nil
	}
	s := strings.Join(strings.Fields(c.text), " ")
	if s == "" {
		return nil
	}
	return &s
}

// decimalNumber is the syntax of a numeric cell (xsd:double). strconv.ParseFloat alone also
// accepts Go literals such as 0x1p4 and 1_000.
var decimalNumber = regexp.MustCompile(`^[+-]?([0-9]+\.?[0-9]*|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

func parseNumber(s string) (float64, bool) {
	if !decimalNumber.MatchString(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsInf(v, 0) && !math.IsNaN(v)
}

// number returns the figure of a numeric cell, or nil. An absent value never becomes zero, and
// texts such as "nu", which the portal publishes instead of a figure, count as unreadable.
func (r tableRow) number(key string) *float64 {
	c := r.cell(key)
	if c.kind == cellNumber {
		if v, ok := parseNumber(c.text); ok {
			return &v
		}
	}
	r.miss(c)
	return nil
}

// miss counts a cell with content that could not be read.
func (r tableRow) miss(c cell) {
	if c.kind != cellEmpty && strings.TrimSpace(c.text) != "" {
		r.t.unreadable++
	}
}

// date turns the published DD/MM/YYYY into YYYY-MM-DD, or returns nil.
func (r tableRow) date(key string) *string {
	c := r.cell(key)
	if c.kind == cellText {
		if d, err := time.Parse("02/01/2006", strings.TrimSpace(c.text)); err == nil {
			s := d.Format(time.DateOnly)
			return &s
		}
	}
	r.miss(c)
	return nil
}

// year reads a four-digit year.
func (r tableRow) year(key string) *int {
	c := r.cell(key)
	if y, err := strconv.Atoi(strings.TrimSpace(c.text)); err == nil && y >= MinYear && y <= MaxYear {
		return &y
	}
	r.miss(c)
	return nil
}

// yesNo reads "Sí" or "No".
func (r tableRow) yesNo(key string) *bool {
	c := r.cell(key)
	switch foldText(c.text) {
	case "si":
		v := true
		return &v
	case "no":
		v := false
		return &v
	}
	r.miss(c)
	return nil
}
