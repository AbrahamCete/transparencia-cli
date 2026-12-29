package rpt

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A cell can contain line breaks, so the dot matches them too: the live line of H.2 ends with one.
var (
	keySection = regexp.MustCompile(`(?s)^\s*([0-9]{1,2})\.-\s*(\S.*)$`)
	// A key line has the code, at least two spaces, and the description. Codes such as
	// "D7 1.1 I" contain single spaces.
	keyLine = regexp.MustCompile(`(?s)^\s*(\S+(?: \S+)*?)\s{2,}(\S.*)$`)
	// A single space is enough before a quoted description, as in H.2 "Estos puestos.
	// The code must contain a digit, so that a quotation inside a sentence does not make one.
	quotedKeyLine = regexp.MustCompile(`(?s)^\s*(\S*[0-9]\S*) (["“«].*)$`)
)

// Keys explains one code, or lists every line of the key sheets.
func (c *Client) Keys(ctx context.Context, q KeysQuery) (*KeysResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	p, err := c.plan(ctx, q.Kind, q.Ministry)
	if err != nil {
		return nil, err
	}
	want := strings.Join(strings.Fields(q.Code), " ")
	res := &KeysResult{Keys: []Key{}, Warnings: append([]Warning{statusWarning()}, p.warnings...), Sources: []Source{}}
	release, err := c.holdNational(ctx, p.jobs)
	if err != nil {
		return nil, err
	}
	defer release()
	var budget textBudget
	seen := map[Key]bool{}
	for _, j := range p.jobs {
		sheetFound := true
		src, err := c.withWorkbook(ctx, j, func(wb *workbook, src *Source) error {
			if _, ok := wb.sheets[foldText(keySheet)]; !ok {
				sheetFound = false
				return nil
			}
			shared, err := wb.sharedStrings(ctx)
			if err != nil {
				return err
			}
			if err := wb.snapshot(ctx, shared, src); err != nil {
				return err
			}
			return wb.keys(ctx, j.kind, shared, &budget, want, func(k Key) error {
				if seen[k] {
					return nil
				}
				if len(res.Keys) >= maxKeys {
					return formatErrorf("the key sheets contain too many keys")
				}
				seen[k] = true
				res.Keys = append(res.Keys, k)
				return nil
			})
		})
		if err != nil {
			return nil, err
		}
		if !sheetFound {
			res.Warnings = append(res.Warnings, Warning{"no_key_sheet", "There is no key sheet in " + j.label() + ". Query without ministry to use the national one."})
			continue
		}
		res.Sources = append(res.Sources, src)
	}
	if len(res.Keys) == 0 {
		msg := "the key sheets do not explain that code"
		if q.Ministry != "" {
			msg += "; the sheet of a ministry only has the codes that it uses, so try without ministry"
		}
		return nil, &NotFoundError{Message: msg}
	}
	if slices.ContainsFunc(res.Keys, func(k Key) bool { return k.OutOfOrder }) {
		res.Warnings = append(res.Warnings, Warning{"section_out_of_order", "Some keys are below a heading that the source repeats out of order, so their section may be wrong."})
	}
	return res, nil
}

// snapshot reads the dates above the header of the data sheet.
func (wb *workbook) snapshot(ctx context.Context, shared *stringTable, src *Source) error {
	sheet, err := wb.dataSheetName()
	if err != nil {
		return err
	}
	n := 0
	return wb.rows(ctx, sheet, shared, func(cells []cell) error {
		if n++; n > maxHeadRows || isHeaderRow(cells) {
			return errStop
		}
		readSnapshot(cells, src)
		return nil
	})
}

// keys streams the key sheet. An empty want selects every line.
func (wb *workbook) keys(ctx context.Context, kind string, shared *stringTable, budget *textBudget, want string, found func(Key) error) error {
	section, number, outOfOrder := "", 0, false
	return wb.rows(ctx, keySheet, shared, func(cells []cell) error {
		if len(cells) == 0 || strings.TrimSpace(cells[0].text) == "" {
			return nil
		}
		line := cells[0].text
		if len(line) > maxKeyBytes {
			return formatErrorf("a key is too long")
		}
		if m := keySection.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			section = strings.TrimSuffix(strings.Join(strings.Fields(m[2]), " "), ":")
			outOfOrder = n < number
			number = max(number, n)
			return nil
		}
		code, description := "", line
		m := keyLine.FindStringSubmatch(line)
		if m == nil {
			m = quotedKeyLine.FindStringSubmatch(line)
		}
		if m != nil {
			code, description = m[1], m[2]
		}
		if want != "" && !strings.EqualFold(code, want) {
			return nil
		}
		copied, err := budget.text(cell{cellText, description}, maxKeyBytes)
		if err != nil {
			return err
		}
		if budget.used += len(code) + len(section) + keyOverhead; budget.used > maxRetainedBytes {
			return formatErrorf("the key sheet is too large")
		}
		return found(Key{Kind: kind, Section: strings.Clone(section), Code: strings.Clone(code), Description: valueOr(copied, ""), OutOfOrder: outOfOrder})
	})
}
