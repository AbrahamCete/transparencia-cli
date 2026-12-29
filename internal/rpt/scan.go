package rpt

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const (
	dataSheet = "Relación de puestos"
	keySheet  = "Claves Utilizadas"
	// maxHeadRows is how far the header row is looked for. It is row 4 in most workbooks and
	// row 5 in the PL workbooks of the ministries, which start with the collective agreement.
	maxHeadRows = 12
)

func datasetName(j job) string {
	name := "Relación de Puestos de Trabajo, personal funcionario"
	if j.kind == KindPL {
		name = "Relación de Puestos de Trabajo, personal laboral"
	}
	if j.national {
		return name + " (conjunto nacional)"
	}
	return name
}

// Slot is an execution slot of the caller that a query does not need while it waits.
type Slot interface {
	Release()
	// Acquire takes the slot again. After an error the caller does not hold it.
	Acquire(ctx context.Context) error
}

type slotKey struct{}

// WithSlot returns a context whose queries release slot while they wait for the national
// workbooks, so that waiting queries do not block those that could run.
func WithSlot(ctx context.Context, slot Slot) context.Context {
	return context.WithValue(ctx, slotKey{}, slot)
}

// holdNational reserves the national workbooks when jobs include one. Only one query uses
// them at a time, because each takes 30 MB and seconds of work. The reservation covers the
// whole query, so a query that waits holds no partial results.
func (c *Client) holdNational(ctx context.Context, jobs []job) (release func(), err error) {
	if !slices.ContainsFunc(jobs, func(j job) bool { return j.national }) {
		return func() {}, nil
	}
	release = func() { <-c.national }
	select {
	case c.national <- struct{}{}:
		return release, nil
	default:
	}
	slot, _ := ctx.Value(slotKey{}).(Slot)
	if slot != nil {
		slot.Release()
	}
	select {
	case c.national <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if slot != nil {
		if err := slot.Acquire(ctx); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

// withWorkbook downloads, checks, and opens one workbook for the duration of use. The caller
// holds the national workbooks if j is one of them.
func (c *Client) withWorkbook(ctx context.Context, j job, use func(wb *workbook, src *Source) error) (Source, error) {
	size, limits := int64(maxMinistryWorkbook), ministryLimits
	if j.national {
		size, limits = maxNationalWorkbook, nationalLimits
	}
	p, cached, err := c.fetch(ctx, j.path, j.label(), size, func(ctx context.Context, body []byte) error {
		wb, err := openWorkbook(ctx, body, limits)
		if err != nil {
			return err
		}
		return wb.verify(ctx)
	})
	if err != nil {
		return Source{}, err
	}
	src := c.source(datasetName(j), j.path, p, cached)
	wb, err := openWorkbook(ctx, p.body, limits)
	if err == nil {
		err = use(wb, &src)
	}
	if err != nil {
		return Source{}, readError(ctx, err, j.label())
	}
	return src, nil
}

// dataSheetName finds the sheet with the posts. One live workbook calls it "octubre".
func (wb *workbook) dataSheetName() (string, error) {
	if _, ok := wb.sheets[foldText(dataSheet)]; ok {
		return dataSheet, nil
	}
	if len(wb.names) == 0 {
		return "", formatErrorf("the workbook has no sheets")
	}
	return wb.names[0], nil
}

// scanReport is what a scan learns besides the rows.
type scanReport struct {
	missing   []string
	codeless  int
	badStatus int
}

// scanPosts streams the posts of one workbook. visit may return errStop.
func (c *Client) scanPosts(ctx context.Context, j job, visit func(*row) error) (Source, scanReport, error) {
	var report scanReport
	src, err := c.withWorkbook(ctx, j, func(wb *workbook, src *Source) error {
		sheet, err := wb.dataSheetName()
		if err != nil {
			return err
		}
		shared, err := wb.sharedStrings(ctx)
		if err != nil {
			return err
		}
		r := row{kind: j.kind}
		head := 0
		err = wb.rows(ctx, sheet, shared, func(cells []cell) error {
			if r.cols == nil {
				if head++; head > maxHeadRows {
					return formatErrorf("the header row was not found")
				}
				if !isHeaderRow(cells) {
					readSnapshot(cells, src)
					return nil
				}
				r.cols, report.missing, err = mapColumns(j.kind, cells)
				return err
			}
			r.cells = cells
			if err := r.check(); err != nil {
				return err
			}
			if r.text(colPost) == "" {
				if slices.ContainsFunc(cells, func(c cell) bool { return strings.TrimSpace(c.text) != "" }) {
					report.codeless++
				}
				return nil
			}
			if j.body != "" && r.text(colMinistry) != j.body {
				return nil
			}
			if s := r.text(colStatus); s != StatusVacant && s != StatusNotVacant {
				report.badStatus++
			}
			return visit(&r)
		})
		if err == nil && r.cols == nil {
			err = formatErrorf("the header row was not found")
		}
		return err
	})
	return src, report, err
}

// readSnapshot reads one line above the header, such as "F.Vigencia:" and its date.
func readSnapshot(cells []cell, src *Source) {
	if len(cells) < 2 {
		return
	}
	switch foldText(cells[0].text) {
	case "f vigencia":
		if d, ok := parseDate(cells[1]); ok {
			src.SnapshotDate = &d
		}
	case "f extraccion":
		if d, ok := parseDate(cells[1]); ok {
			src.ExtractionDate = &d
		}
	}
}

// statusWarning accompanies every result that shows or counts the status.
func statusWarning() Warning {
	return Warning{"vacancy_status_not_legal", `Status "V" (vacante) is not an open job offer: the post may already be committed. Official notice: "` + StatusNotice + `" (` + StatusNoticeURL + `)`}
}

// eachPost reads every post that a query covers. skip can leave out the remaining workbooks
// of a kind.
func (c *Client) eachPost(ctx context.Context, kind, ministry string, skip func(kind string) bool, visit func(*row) error) ([]Warning, []Source, error) {
	p, err := c.plan(ctx, kind, ministry)
	if err != nil {
		return nil, nil, err
	}
	release, err := c.holdNational(ctx, p.jobs)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	warnings := append([]Warning{statusWarning()}, p.warnings...)
	sources := []Source{}
	seen := 0
	for _, j := range p.jobs {
		if skip != nil && skip(j.kind) {
			continue
		}
		src, report, err := c.scanPosts(ctx, j, func(r *row) error { seen++; return visit(r) })
		if err != nil {
			return nil, nil, err
		}
		sources = append(sources, src)
		warnings = append(warnings, report.warnings(j, src)...)
	}
	if p.unproven && seen == 0 {
		return nil, nil, &NotFoundError{Message: "no post of the job catalogue belongs to that ministry code"}
	}
	if len(p.jobs) == 0 {
		sources = append(sources, p.pages...)
	}
	return append(warnings, snapshotWarnings(sources)...), sources, nil
}

func (r scanReport) warnings(j job, src Source) []Warning {
	var out []Warning
	if len(r.missing) > 0 {
		out = append(out, Warning{"missing_columns", fmt.Sprintf("Columns not found in %s, so their fields are null: %s.", j.label(), strings.Join(r.missing, ", "))})
	}
	if r.codeless > 0 {
		out = append(out, Warning{"rows_without_code", fmt.Sprintf("%d rows of %s have no post code and were left out.", r.codeless, j.label())})
	}
	if r.badStatus > 0 {
		out = append(out, Warning{"unknown_status", fmt.Sprintf("%d posts of %s have a status other than V and NV.", r.badStatus, j.label())})
	}
	if src.SnapshotDate == nil {
		out = append(out, Warning{"snapshot_date_missing", "The reference date of " + j.label() + " could not be read. Its file name says " + j.date + "."})
	} else if *src.SnapshotDate != j.date {
		out = append(out, Warning{"snapshot_date_mismatch", fmt.Sprintf("The file name of %s says %s, but its content is dated %s.", j.label(), j.date, *src.SnapshotDate)})
	}
	return out
}

func snapshotWarnings(sources []Source) []Warning {
	first := ""
	for _, s := range sources {
		if s.SnapshotDate == nil {
			continue
		}
		if first == "" {
			first = *s.SnapshotDate
		} else if first != *s.SnapshotDate {
			return []Warning{{"mixed_snapshots", "The workbooks have different reference dates. See sources."}}
		}
	}
	return nil
}
