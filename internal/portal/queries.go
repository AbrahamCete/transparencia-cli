package portal

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"unicode/utf8"
)

// category is one supported category of the portal.
type category struct {
	command     string
	portal      string // category code of exports
	slug        string // category code of the search page
	title       string // name in the portal
	description string
	order       string // the portal's own sort order
	narrow      string // filters that make a result smaller
	columns     []column
}

var (
	catSalaries = &category{
		command: "salaries", portal: "retribuciones_ind",
		slug:        "retribuciones", // the page ignores "anyo" with the export's own code
		title:       "Retribuciones",
		description: "Gross annual pay of senior posts (altos cargos)",
		order:       `{"anyo":"DESC","tipo":"ASC","ministerio":"ASC"}`,
		narrow:      "ministry, year, or query (--ministry, --year, --query)",
		columns: []column{
			{"position", "", []string{"altocargo"}}, {"body", "", []string{"organismo"}}, {"ministry", "", []string{"ministerio"}},
			{"amount", "€", []string{"retribucion"}}, {"year", "", []string{"ano"}},
		},
	}
	catAgreements = &category{
		command: "agreements", portal: "convenios", slug: "convenios",
		title:       "Convenios y encomiendas",
		description: "Agreements (convenios) and management assignments (encomiendas) of the central government",
		order:       `{"historico":"ASC","rango":"ASC","tipo":"ASC","ministerio":"ASC"}`,
		narrow:      "ministry, active, or query (--ministry, --active, --query)",
		columns: []column{
			{"title", "", []string{"titulo"}}, {"ministry", "", []string{"ministerio"}}, {"type", "", []string{"tipologia"}}, {"active", "", []string{"vigente"}},
		},
	}
	catAuthorisations = &category{
		command: "revolving-door", portal: "autorizaciones_ind", slug: "autorizaciones_ind",
		title:       "Actividad privada",
		description: "Authorisations for private activities of former senior officials",
		order:       `{"historico":"ASC","identificadorContenido":"DESC"}`,
		narrow:      "ministry or query (--ministry, --query)",
		columns: []column{
			{"name", "", []string{"nombre"}}, {"position", "", []string{"altocargo"}}, {"ministry", "", []string{"ministerio"}},
			{"left", "", []string{"fechadecese"}},
			{"company", "", []string{"empresa/atividadautorizada", "empresa/actividadautorizada"}}, // the first one is the published typo
			{"authorised", "", []string{"fechadeautorizacion"}},
		},
	}
	catSeverance = &category{
		command: "severance", portal: "indemnizaciones_ind", slug: "indemnizaciones_ind",
		title:       "Indemnizaciones tras cese",
		description: "Compensation of former senior officials after leaving office",
		order:       `{"historico":"ASC"}`,
		narrow:      "ministry or query (--ministry, --query)",
		columns: []column{
			{"name", "", []string{"nombre"}}, {"ministry", "", []string{"ministerio"}}, {"position", "", []string{"cargo"}},
			{"left", "", []string{"fechadecese"}}, {"start", "", []string{"fechainiciodepercepcion"}}, {"end", "", []string{"fechafindepercepcion"}},
			{"monthly", "€", []string{"percepcionmensual"}}, {"total", "€", []string{"totalpercibido"}},
		},
	}
	categories = []*category{catSalaries, catAgreements, catAuthorisations, catSeverance}
)

var excluded = []ExcludedCategory{
	{"contratos", "Public contracts have dedicated sources and tools."},
	{"subvenciones", "Public grants have dedicated sources and tools."},
	{"eeppcompatibilidades_ind", "More records than one export can hold, and no filter is known to split them completely."},
	{"bienesinmuebles_ind", "More records than one export can hold, and no filter is known to split them completely."},
}

// Categories lists the supported categories with their current totals.
func (c *Client) Categories(ctx context.Context) (*CategoriesResult, error) {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	res := &CategoriesResult{ExportCap: ExportCap, Excluded: excluded, Provenance: Provenance{Warnings: []Warning{}}}
	for _, cat := range categories {
		page, src, err := c.lookup(ctx, selection{cat: cat})
		if err != nil {
			return nil, err
		}
		res.Categories = append(res.Categories, CategoryInfo{
			Command: cat.command, PortalCategory: cat.portal, Description: cat.description,
			PortalTotal: page.Total, FitsOneExport: page.Total <= ExportCap,
		})
		res.Sources = append(res.Sources, src)
	}
	return res, nil
}

// Salaries returns the pay of senior posts.
func (c *Client) Salaries(ctx context.Context, q Query) (*Result[Salary], error) {
	return run(ctx, c, catSalaries, q, func(r tableRow) (Salary, bool) {
		s := Salary{Position: r.text("position"), Body: r.text("body"), Ministry: r.text("ministry"), Amount: r.number("amount"), Year: r.year("year")}
		return s, q.Year == 0 || s.Year != nil && *s.Year == q.Year
	})
}

// Agreements returns agreements and management assignments.
func (c *Client) Agreements(ctx context.Context, q Query) (*Result[Agreement], error) {
	return run(ctx, c, catAgreements, q, func(r tableRow) (Agreement, bool) {
		a := Agreement{Title: r.text("title"), Ministry: r.text("ministry"), Type: r.text("type"), Active: r.yesNo("active")}
		return a, q.Active == nil || a.Active != nil && *a.Active == *q.Active
	})
}

// RevolvingDoor returns authorisations for private activities after leaving office.
func (c *Client) RevolvingDoor(ctx context.Context, q Query) (*Result[Authorisation], error) {
	return run(ctx, c, catAuthorisations, q, func(r tableRow) (Authorisation, bool) {
		return Authorisation{
			Name: r.text("name"), Position: r.text("position"), Ministry: r.text("ministry"), LeftOffice: r.date("left"),
			Company: r.text("company"), AuthorisedDate: r.date("authorised"),
		}, true
	})
}

// Severance returns payments to former senior officials.
func (c *Client) Severance(ctx context.Context, q Query) (*Result[Severance], error) {
	return run(ctx, c, catSeverance, q, func(r tableRow) (Severance, bool) {
		return Severance{
			Name: r.text("name"), Ministry: r.text("ministry"), Position: r.text("position"), LeftOffice: r.date("left"),
			Start: r.date("start"), End: r.date("end"), Monthly: r.number("monthly"), Total: r.number("total"),
		}, true
	})
}

// run answers one query. decode also reports whether a row satisfies the filters that the
// portal claims to have applied.
func run[T any](ctx context.Context, c *Client, cat *category, q Query, decode func(tableRow) (T, bool)) (*Result[T], error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	res := &Result[T]{Category: cat.portal, Filters: Filters{Active: q.Active, Text: q.Text, Company: q.Company}}
	res.Warnings = []Warning{}
	warn := func(code, format string, args ...any) {
		res.Warnings = append(res.Warnings, Warning{code, fmt.Sprintf(format, args...)})
	}
	sel := selection{cat: cat, year: q.Year, active: q.Active}
	if q.Year != 0 {
		res.Filters.Year = &q.Year
	}
	if q.Ministry != "" {
		page, src, err := c.lookup(ctx, directory)
		if err != nil {
			return nil, err
		}
		if res.Filters.Ministry, err = resolveMinistry(page.Ministries, q.Ministry); err != nil {
			return nil, err
		}
		sel.codes = res.Filters.Ministry.Codes
		res.Sources = append(res.Sources, src)
		res.Warnings = append(res.Warnings, ministryGap)
	}
	page, src, err := c.lookup(ctx, sel)
	if err != nil {
		return nil, err
	}
	total, words := page.Total, foldWords(q.Text)
	if total > ExportCap && len(words) > 0 {
		var narrowed selection
		if narrowed, page, src, err = c.narrow(ctx, sel, page, src, words); err != nil {
			return nil, err
		}
		if narrowed.term != "" {
			warn(WarnPortalTextSearch, "The filters select %d records, more than one export can hold, so the portal's own search for %q preselected %d of them. Rows that only match in the full document, and not in a published column, are left out.", total, narrowed.term, page.Total)
		}
		sel, res.Filters.PortalTerm, total = narrowed, narrowed.term, page.Total
	}
	res.PortalTotal = total
	res.Sources = append(res.Sources, src)

	var rows []T
	if total > 0 {
		var t *table
		var mismatched int
		company := foldWords(q.Company)
		t, src, err = c.export(ctx, sel, total, func(r tableRow) error {
			res.ExportedRows++
			row, ok := decode(r)
			switch {
			case !ok:
				mismatched++
			case containsWords(words, r.texts(cat.columns)...) && containsWords(company, value(r.text("company"))):
				rows = append(rows, row)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		res.Sources = append(res.Sources, src)
		if want := min(total, ExportCap); res.ExportedRows != want {
			warn(WarnRowCount, "The portal announced %d records, so the export should have %d rows, but it has %d. The result may be incomplete.", total, want, res.ExportedRows)
		}
		if mismatched > 0 {
			warn(WarnFilterMismatch, "%d exported rows do not satisfy the requested filters and were left out.", mismatched)
		}
		if t.unreadable > 0 {
			warn(WarnUnreadable, "%d cells do not contain the expected figure, date, or yes/no value. They are null.", t.unreadable)
		}
	}
	if res.Truncated = total > res.ExportedRows; res.Truncated {
		warn(WarnTruncated, "INCOMPLETE: the portal has %d records for these filters, but this result is based on only %d of them, because one export holds at most %d rows. Do not count, add up, or rank these rows as if they were all. Narrow the search by %s.", total, res.ExportedRows, ExportCap, cat.narrow)
	}
	res.Page, res.Rows = paginate(rows, q.Limit, q.Offset)
	return res, nil
}

func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// texts returns every published column of a row.
func (r tableRow) texts(columns []column) []string {
	out := make([]string, 0, len(columns))
	for _, c := range columns {
		out = append(out, value(r.text(c.key)))
	}
	return out
}

const (
	maxNarrowingLookups = 4
	minTermLength       = 3 // the portal does not index shorter words reliably
)

// narrow lets the portal's text search preselect rows. That search joins several words with
// OR, so it gets one word: the first one whose results fit in an export, or else the rarest.
// The caller checks all words again. If no word helps, the selection stays as it is.
func (c *Client) narrow(ctx context.Context, sel selection, page *searchPage, src Source, words []string) (selection, *searchPage, Source, error) {
	terms := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return utf8.RuneCountInString(w) < minTermLength })
	slices.SortStableFunc(terms, func(a, b string) int { return utf8.RuneCountInString(b) - utf8.RuneCountInString(a) })
	terms = slices.Compact(terms)
	terms = terms[:min(len(terms), maxNarrowingLookups)]
	best, bestPage, bestSrc := sel, page, src
	unknown := 0
	for _, term := range terms {
		trial := sel
		trial.term = term
		p, s, err := c.lookup(ctx, trial)
		if err != nil {
			return sel, nil, Source{}, err
		}
		if p.Total == 0 { // an unknown word, or one that the portal does not index
			if unknown++; unknown == len(terms) {
				return trial, p, s, nil
			}
			continue
		}
		if p.Total < bestPage.Total {
			best, bestPage, bestSrc = trial, p, s
		}
		if p.Total <= ExportCap {
			break
		}
	}
	return best, bestPage, bestSrc, nil
}

// export downloads the rows of a selection and streams them to visit.
func (c *Client) export(ctx context.Context, sel selection, total int, visit func(tableRow) error) (*table, Source, error) {
	label := "the export of " + sel.cat.portal
	path, err := sel.exportPath(total)
	if err != nil {
		return nil, Source{}, err
	}
	p, cached, err := c.fetch(ctx, path, label, maxExportBytes, func(ctx context.Context, body []byte) ([]byte, error) {
		inner, err := unwrapExport(ctx, body)
		if err != nil {
			return nil, err
		}
		wb, err := openWorkbook(ctx, inner)
		if err != nil {
			return nil, err
		}
		return inner, wb.verify(ctx, exportSheet)
	})
	if err != nil {
		return nil, Source{}, err
	}
	t, err := readExport(ctx, p.body, sel.cat.columns, visit)
	if err != nil {
		return nil, Source{}, readError(ctx, err, label)
	}
	return t, c.source("Export ("+strconv.Itoa(min(total, ExportCap))+" rows requested): "+sel.cat.title, path, p, cached), nil
}

func readExport(ctx context.Context, body []byte, columns []column, visit func(tableRow) error) (*table, error) {
	wb, err := openWorkbook(ctx, body)
	if err != nil {
		return nil, err
	}
	shared, err := wb.sharedStrings(ctx)
	if err != nil {
		return nil, err
	}
	return readTable(ctx, wb, shared, columns, visit)
}
