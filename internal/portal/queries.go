package portal

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	byYear      bool   // a text search in a large set can be split into one export per year
	// indexed says that the portal's own text search finds the words of the published columns.
	// For the other categories it does not: "ministro" finds none of 337 salaries, and
	// "telefonica" none of 5 authorisations.
	indexed bool
	columns []column
}

var (
	catSalaries = &category{
		command: "salaries", portal: "retribuciones_ind",
		slug:        "retribuciones", // the page ignores "anyo" with the export's own code
		title:       "Retribuciones",
		description: "Gross annual pay of senior posts (altos cargos)",
		order:       `{"anyo":"DESC","tipo":"ASC","ministerio":"ASC"}`,
		narrow:      "ministry, year, or query (--ministry, --year, --query)",
		byYear:      true,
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
		narrow:      "ministry and active (--ministry, --active), or by a query with a word that the portal's own search finds (--query)",
		indexed:     true,
		columns: []column{
			{"title", "", []string{"titulo"}}, {"ministry", "", []string{"ministerio"}}, {"type", "", []string{"tipologia"}}, {"active", "", []string{"vigente"}},
		},
	}
	catAuthorisations = &category{
		command: "revolving-door", portal: "autorizaciones_ind", slug: "autorizaciones_ind",
		title:       "Actividad privada",
		description: "Authorisations for private activities of former senior officials",
		order:       `{"historico":"ASC","identificadorContenido":"DESC"}`,
		narrow:      "ministry (--ministry)",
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
		narrow:      "ministry (--ministry)",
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
	return run(ctx, c, catSalaries, q, compareSalaries, func(sel selection, r tableRow) (Salary, bool) {
		s := Salary{Position: r.text("position"), Body: r.text("body"), Ministry: r.text("ministry"), Amount: r.number("amount"), Year: r.year("year")}
		return s, sel.year == 0 || s.Year != nil && *s.Year == sel.year
	})
}

// Agreements returns agreements and management assignments.
func (c *Client) Agreements(ctx context.Context, q Query) (*Result[Agreement], error) {
	return run(ctx, c, catAgreements, q, compareAgreements, func(sel selection, r tableRow) (Agreement, bool) {
		a := Agreement{Title: r.text("title"), Ministry: r.text("ministry"), Type: r.text("type"), Active: r.yesNo("active")}
		return a, sel.active == nil || a.Active != nil && *a.Active == *sel.active
	})
}

// RevolvingDoor returns authorisations for private activities after leaving office.
func (c *Client) RevolvingDoor(ctx context.Context, q Query) (*Result[Authorisation], error) {
	return run(ctx, c, catAuthorisations, q, compareAuthorisations, func(_ selection, r tableRow) (Authorisation, bool) {
		return Authorisation{
			Name: r.text("name"), Position: r.text("position"), Ministry: r.text("ministry"), LeftOffice: r.date("left"),
			Company: r.text("company"), AuthorisedDate: r.date("authorised"),
		}, true
	})
}

// Severance returns payments to former senior officials.
func (c *Client) Severance(ctx context.Context, q Query) (*Result[Severance], error) {
	return run(ctx, c, catSeverance, q, compareSeverance, func(_ selection, r tableRow) (Severance, bool) {
		return Severance{
			Name: r.text("name"), Ministry: r.text("ministry"), Position: r.text("position"), LeftOffice: r.date("left"),
			Start: r.date("start"), End: r.date("end"), Monthly: r.number("monthly"), Total: r.number("total"),
		}, true
	})
}

// run answers one query. decode also reports whether a row satisfies the filters that the
// portal claims to have applied. compare must be a total order over all columns: the portal
// returns rows with equal sort keys in another order each time, and pages of separate commands
// have to fit together.
func run[T any](ctx context.Context, c *Client, cat *category, q Query, compare func(a, b T) int, decode func(selection, tableRow) (T, bool)) (*Result[T], error) {
	if err := q.Validate(); err != nil {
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
	res.PortalTotal, res.BasePortalTotal = page.Total, page.Total

	const accentHint = " That search distinguishes accents in some words, so write the words of the query with their accents."
	words, company := foldWords(q.Text), foldWords(q.Company)
	split := false
	if page.Total > ExportCap && len(words) > 0 {
		switch {
		case cat.byYear && sel.year == 0:
			split = true
		case cat.indexed:
			narrowed, p, s, err := c.narrow(ctx, sel, page, src, queryWords(q.Text))
			if err != nil {
				return nil, err
			}
			if narrowed.term != "" {
				hint := ""
				if !strings.Contains(narrowed.term, " ") { // only one spelling is known
					hint = accentHint
				}
				warn(WarnPortalTextSearch, "The filters select %d records (base_portal_total), more than one export can hold, so the portal's own search for %q preselected %d of them (portal_total). Several spellings of a word are alternatives. The portal decides which records contain the word. Rows that its search does not find are left out, even if a published column has the word.%s", page.Total, narrowed.term, p.Total, hint)
			} else if p == nil {
				warn(WarnPortalTextSearch, "The portal's own search finds none of the words of the query. That is not proof that no row has them, so the search was not used, and the words were only looked up in the exported rows."+accentHint)
				p, s = page, src
			}
			sel, page, src = narrowed, p, s
			res.Filters.PortalTerm, res.PortalTotal = sel.term, page.Total
		}
	}
	res.Sources = append(res.Sources, src)

	load := func(ctx context.Context, sel selection, total int) (*part[T], error) {
		p := &part[T]{sel: sel, total: total}
		if total == 0 {
			return p, nil
		}
		t, src, err := c.export(ctx, sel, total, func(r tableRow) error {
			p.exported++
			row, ok := decode(sel, r)
			switch {
			case !ok:
				p.mismatched++
			case containsWords(words, r.texts(cat.columns)...) && containsWords(company, value(r.text("company"))):
				p.rows = append(p.rows, row)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		p.unreadable, p.sources = t.unreadable, []Source{src}
		return p, nil
	}
	var parts []*part[T]
	if split {
		parts, err = loadYears(ctx, c, sel, load)
	} else {
		parts = make([]*part[T], 1)
		parts[0], err = load(ctx, sel, page.Total)
	}
	if err != nil {
		return nil, err
	}

	var rows []T
	var sum, mismatched, unreadable int
	for _, p := range parts {
		rows = append(rows, p.rows...)
		sum += p.total
		res.ExportedRows += p.exported
		mismatched += p.mismatched
		unreadable += p.unreadable
		res.Sources = append(res.Sources, p.sources...)
		res.Truncated = res.Truncated || p.exported < p.total
		if want := min(p.total, ExportCap); p.exported != want {
			scope := ""
			if split {
				scope = fmt.Sprintf(" for %d", p.sel.year)
			}
			warn(WarnRowCount, "The portal announced %d records%s, so the export should have %d rows, but it has %d. The result may be incomplete.", p.total, scope, want, p.exported)
		}
	}
	if split {
		// Records without a year in the range stay visible as missing. New records can make the
		// sum larger than a cached total.
		res.Truncated = res.Truncated || sum < res.PortalTotal
		res.PortalTotal = max(res.PortalTotal, sum)
		res.BasePortalTotal = res.PortalTotal
	}
	if mismatched > 0 {
		warn(WarnFilterMismatch, "%d exported rows do not satisfy the requested filters and were left out.", mismatched)
	}
	if unreadable > 0 {
		warn(WarnUnreadable, "%d cells do not contain the expected figure, date, or yes/no value. They are null.", unreadable)
	}
	if res.Truncated {
		warn(WarnTruncated, "INCOMPLETE: the portal has %d records for these filters, but this result is based on only %d of them. One export holds at most %d rows. Do not count, add up, or rank these rows as if they were all. The portal chooses the exported rows, and its choice may vary between requests, so pages of this result may skip or repeat rows. Narrow the search by %s.", res.PortalTotal, res.ExportedRows, ExportCap, cat.narrow)
	}
	if cat == catAgreements && !res.Truncated && res.ExportedRows > exportChunk {
		warn(WarnUnstableExport, "The portal builds exports of more than %d rows in several steps without a stable order, so this one can repeat a few rows in place of others. The totals are right, but treat total_matched as approximate, by about 1%%. Narrow the search by %s for an exact result.", exportChunk, cat.narrow)
	}
	slices.SortFunc(rows, compare)
	res.Page, res.Rows = paginate(rows, q.Limit, q.Offset)
	return res, nil
}

// part is what one export contributes to a result.
type part[T any] struct {
	sel                              selection
	total                            int // announced by the portal
	exported, mismatched, unreadable int
	rows                             []T // rows that match the query
	sources                          []Source
}

const (
	firstSalaryYear = 2013 // the first published year
	yearWorkers     = 3    // years that are read at the same time; one can take several seconds
)

// loadYears reads a selection as one export per year, from the first published year to the
// current one. The first failure stops the other years.
func loadYears[T any](ctx context.Context, c *Client, sel selection, load func(context.Context, selection, int) (*part[T], error)) ([]*part[T], error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	parts := make([]*part[T], max(c.now().Year()-firstSalaryYear+1, 0))
	loadYear := func(i int) error {
		one := sel
		one.year = firstSalaryYear + i
		page, src, err := c.lookup(ctx, one)
		if err != nil {
			return err
		}
		p, err := load(ctx, one, page.Total)
		if err != nil {
			return err
		}
		p.sources = append([]Source{src}, p.sources...)
		parts[i] = p
		return nil
	}
	var next atomic.Int32
	var wg sync.WaitGroup
	for range yearWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1)) - 1; i < len(parts) && ctx.Err() == nil; i = int(next.Add(1)) - 1 {
				if err := loadYear(i); err != nil {
					cancel(err) // only the first cause counts
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return parts, nil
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

// exportChunk is the number of rows that the portal reads at a time for an export.
const exportChunk = 1000

const (
	maxNarrowingLookups = 4
	minTermLength       = 3 // the portal does not index shorter words reliably
)

// narrow lets the portal's text search preselect rows. That search joins several words with
// OR, so it gets one word, in all its spellings: the first one whose results fit in an export,
// or else the rarest.
// The caller checks all words again. If no word helps, the selection stays as it is. If the
// portal finds none of the words, the returned page is nil.
func (c *Client) narrow(ctx context.Context, sel selection, page *searchPage, src Source, words []queryWord) (selection, *searchPage, Source, error) {
	var terms []queryWord
	for _, w := range words {
		if utf8.RuneCountInString(w.folded) < minTermLength {
			continue
		}
		i := slices.IndexFunc(terms, func(t queryWord) bool { return t.folded == w.folded })
		if i < 0 {
			terms = append(terms, w)
			continue
		}
		for _, s := range w.spellings { // "león leon"
			if !slices.Contains(terms[i].spellings, s) {
				terms[i].spellings = append(terms[i].spellings, s)
			}
		}
	}
	slices.SortStableFunc(terms, func(a, b queryWord) int {
		return utf8.RuneCountInString(b.folded) - utf8.RuneCountInString(a.folded)
	})
	terms = terms[:min(len(terms), maxNarrowingLookups)]
	best, bestPage, bestSrc := sel, page, src
	unknown := 0
	for _, term := range terms {
		trial := sel
		trial.term = term.term()
		p, s, err := c.lookup(ctx, trial)
		if err != nil {
			return sel, nil, Source{}, err
		}
		if p.Total == 0 { // an unknown word, or one that the portal does not index
			if unknown++; unknown == len(terms) {
				return sel, nil, Source{}, nil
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

// export downloads the rows of a selection and streams them to visit. Only an export that can
// be read completely, and that has the expected number of rows, stays in the cache.
func (c *Client) export(ctx context.Context, sel selection, total int, visit func(tableRow) error) (*table, Source, error) {
	label := "the export of " + sel.cat.portal
	path, err := sel.exportPath(total)
	if err != nil {
		return nil, Source{}, err
	}
	p, cached, err := c.fetchIf(ctx, path, label, maxExportBytes, func(ctx context.Context, body []byte) ([]byte, bool, error) {
		inner, err := unwrapExport(ctx, body)
		if err != nil {
			return nil, false, err
		}
		wb, err := openWorkbook(ctx, inner)
		if err != nil {
			return nil, false, err
		}
		if err := wb.verify(ctx, exportSheet); err != nil {
			return nil, false, err
		}
		rows := 0
		_, err = readExport(ctx, inner, sel.cat.columns, func(tableRow) error { rows++; return nil })
		return inner, rows == min(total, ExportCap), err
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
