package rpt

import "strings"

// Limits on the text that one result keeps. Cells refer to shared strings, so a small
// workbook could otherwise expand to gigabytes when it is encoded. 500 live posts need
// about 0.2 MiB, and all the keys of both workbooks about 0.1 MiB.
const (
	maxRetainedBytes = 4 << 20
	maxFieldBytes    = 512     // one post field; the longest live one has 100 characters
	maxKeyBytes      = 4 << 10 // one line of the key sheet; the longest live one has 510
	maxGroups        = 2000    // distinct values in one breakdown
	maxKeys          = 5000    // keys in one result; both live workbooks have 1157
	keyOverhead      = 256     // memory of one key besides its text: the struct, its map entry, and its JSON
)

// textBudget counts the text that a result keeps. Its zero value is an unused budget.
type textBudget struct{ used int }

// text returns the text of a cell with single spaces, copied so that a result does not
// keep the string table of a workbook alive. It returns nil for a cell without text.
func (b *textBudget) text(c cell, limit int) (*string, error) {
	if len(c.text) > limit {
		return nil, formatErrorf("a cell is too long")
	}
	s := strings.Join(strings.Fields(c.text), " ")
	if s == "" {
		return nil, nil
	}
	if b.used += len(s); b.used > maxRetainedBytes {
		return nil, formatErrorf("the selected rows contain more than %d MiB of text", maxRetainedBytes>>20)
	}
	s = strings.Clone(s)
	return &s, nil
}
