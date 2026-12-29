package rpt

import "strings"

type columnID int

const (
	colMinistry columnID = iota
	colMinistryName
	colCentre
	colCentreName
	colUnit
	colUnitName
	colCountry
	colCountryName
	colProvince
	colProvinceName
	colLocality
	colLocalityName
	colPost
	colTitle
	colShortTitle
	colGroup
	colLevel
	colSupplement
	colPostType
	colProvision
	colAdministration
	colBodies
	colSpecialty
	colFamily
	colCategory
	colArea
	colLabourSpecialty
	colSingular
	colSchedule
	colWorkingDay
	colDegrees
	colTraining
	colResCountry
	colResCountryName
	colResProvince
	colResProvinceName
	colResLocality
	colResLocalityName
	colObservations
	colStatus
	columnCount
)

// columnSpec finds one column in the header row. The PL workbook repeats the header
// "Descripción", so a column of names is found by its position after the column of codes.
type columnSpec struct {
	id       columnID
	header   string
	nameOf   columnID // with an empty header: the column right after this one
	required bool
}

var sharedColumns = []columnSpec{
	{id: colMinistry, header: "Minis.", required: true},
	{id: colMinistryName, nameOf: colMinistry, required: true},
	{id: colCentre, header: "C.Dir"},
	{id: colCentreName, nameOf: colCentre},
	{id: colUnit, header: "Unidad", required: true},
	{id: colUnitName, nameOf: colUnit, required: true},
	{id: colCountry, header: "País U."},
	{id: colCountryName, nameOf: colCountry},
	{id: colProvince, header: "Provincia U.", required: true},
	{id: colProvinceName, nameOf: colProvince, required: true},
	{id: colLocality, header: "Localidad U."},
	{id: colLocalityName, nameOf: colLocality},
	{id: colPost, header: "Puesto", required: true},
	{id: colResCountry, header: "País"},
	{id: colResCountryName, nameOf: colResCountry},
	{id: colResProvince, header: "Provincia"},
	{id: colResProvinceName, nameOf: colResProvince},
	{id: colResLocality, header: "Localidad"},
	{id: colResLocalityName, nameOf: colResLocality},
	{id: colObservations, header: "Observaciones"},
	{id: colStatus, header: "Estado", required: true},
}

var kindColumns = map[string][]columnSpec{
	KindPF: {
		{id: colShortTitle, header: "Denominación corta"},
		{id: colTitle, header: "Denominación Larga", required: true},
		{id: colLevel, header: "Nivel", required: true},
		{id: colSupplement, header: "C.Específ.", required: true},
		{id: colPostType, header: "T.Pto."},
		{id: colProvision, header: "Provis."},
		{id: colAdministration, header: "Ad.Pu"},
		{id: colGroup, header: "Gr/Sb", required: true},
		{id: colBodies, header: "Agr.cuer/cuer"},
		{id: colDegrees, header: "Tit.Académica"},
		{id: colTraining, header: "For.Espec."},
	},
	KindPL: {
		{id: colTitle, nameOf: colPost, required: true},
		{id: colGroup, header: "G.Prof.", required: true},
		{id: colSpecialty, header: "Esp.Prof.", required: true},
		{id: colFamily, header: "Fam.Prof."},
		{id: colCategory, header: "Categoria"},
		{id: colArea, header: "A.F."},
		{id: colLabourSpecialty, header: "Esp.Lab."},
		{id: colSingular, header: "C.Singular"},
		{id: colSchedule, header: "C.Horario"},
		{id: colWorkingDay, header: "Jor."},
		{id: colDegrees, header: "T.A."},
		{id: colTraining, header: "F.E."},
	},
}

// columns maps the columns that the client reads to their position, or to -1.
type columns [columnCount]int

func isHeaderRow(cells []cell) bool {
	ministry, post := false, false
	for _, c := range cells {
		switch foldText(c.text) {
		case "minis":
			ministry = true
		case "puesto":
			post = true
		}
	}
	return ministry && post
}

// mapColumns reads the header row of a data sheet. missing lists absent optional columns.
func mapColumns(kind string, header []cell) (cols *columns, missing []string, err error) {
	at := map[string]int{}
	folded := make([]string, len(header))
	for i, c := range header {
		folded[i] = foldText(c.text)
		if _, dup := at[folded[i]]; dup {
			at[folded[i]] = -2
			continue
		}
		at[folded[i]] = i
	}
	cols = &columns{}
	for i := range cols {
		cols[i] = -1
	}
	for _, specs := range [][]columnSpec{sharedColumns, kindColumns[kind]} {
		for _, s := range specs {
			label := s.header
			pos, ok := -1, false
			if s.header != "" {
				if pos, ok = at[foldText(s.header)]; ok && pos == -2 {
					return nil, nil, formatErrorf("the column %q is repeated", s.header)
				}
			} else if code := cols[s.nameOf]; code >= 0 {
				label = "name after " + header[code].text
				if pos = code + 1; pos < len(header) {
					ok = strings.HasPrefix(folded[pos], "denominacion") || strings.HasPrefix(folded[pos], "descripcion")
				}
			} else {
				continue // the missing column of codes is already reported
			}
			switch {
			case ok:
				cols[s.id] = pos
			case s.required:
				return nil, nil, formatErrorf("the column %q is missing", label)
			default:
				missing = append(missing, label)
			}
		}
	}
	return cols, missing, nil
}

// row is one post of a data sheet. It is only valid during the visit.
type row struct {
	kind  string
	cols  *columns
	cells []cell
}

func (r *row) cell(id columnID) cell {
	if i := r.cols[id]; i >= 0 && i < len(r.cells) {
		return r.cells[i]
	}
	return cell{}
}

func (r *row) text(id columnID) string { return strings.TrimSpace(r.cell(id).text) }

// check limits every cell that the client can read, before any of them is used.
func (r *row) check() error {
	for _, i := range r.cols {
		if i >= 0 && i < len(r.cells) && len(r.cells[i].text) > maxFieldBytes {
			return formatErrorf("a cell is too long")
		}
	}
	return nil
}

// reader copies cells into a result and remembers the first error.
type reader struct {
	row    *row
	budget *textBudget
	err    error
}

func (r *reader) text(id columnID) *string {
	if r.err != nil {
		return nil
	}
	s, err := r.budget.text(r.row.cell(id), maxFieldBytes)
	r.err = err
	return s
}

func (r *reader) ref(code, name columnID) *Ref {
	c, n := r.text(code), r.text(name)
	if c == nil && n == nil {
		return nil
	}
	return &Ref{Code: valueOr(c, ""), Name: n}
}

func (r *reader) place(ids ...columnID) Place {
	return Place{Country: r.ref(ids[0], ids[1]), Province: r.ref(ids[2], ids[3]), Locality: r.ref(ids[4], ids[5])}
}

func valueOr[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

// post copies one row. unreadable counts numbers that are not valid; they stay nil.
func (r *row) post(budget *textBudget, unreadable *int) (Post, error) {
	in := &reader{row: r, budget: budget}
	p := Post{
		Kind:         r.kind,
		Code:         valueOr(in.text(colPost), ""),
		Title:        in.text(colTitle),
		Ministry:     valueOr(in.ref(colMinistry, colMinistryName), Ref{}),
		Centre:       in.ref(colCentre, colCentreName),
		Unit:         in.ref(colUnit, colUnitName),
		Location:     in.place(colCountry, colCountryName, colProvince, colProvinceName, colLocality, colLocalityName),
		Observations: in.text(colObservations),
		Status:       valueOr(in.text(colStatus), ""),
	}
	if res := in.place(colResCountry, colResCountryName, colResProvince, colResProvinceName, colResLocality, colResLocalityName); res != (Place{}) {
		p.Residence = &res
	}
	if r.kind == KindPL {
		p.Labour = &LabourTerms{
			Group: in.text(colGroup), Specialty: in.text(colSpecialty), Family: in.text(colFamily), Category: in.text(colCategory),
			FunctionalArea: in.text(colArea), LabourSpecialty: in.text(colLabourSpecialty), SingularSupplement: in.text(colSingular),
			ScheduleSupplement: in.text(colSchedule), WorkingDay: in.text(colWorkingDay), Degrees: in.text(colDegrees), Training: in.text(colTraining),
		}
		return p, in.err
	}
	p.ShortTitle = in.text(colShortTitle)
	t := &CivilServantTerms{
		PostType: in.text(colPostType), Provision: in.text(colProvision), Administration: in.text(colAdministration), Group: in.text(colGroup),
		Bodies: in.text(colBodies), Degrees: in.text(colDegrees), Training: in.text(colTraining),
	}
	if c := r.cell(colLevel); strings.TrimSpace(c.text) != "" {
		if n, ok := parseLevel(c); ok {
			t.Level = &n
		} else {
			*unreadable++
		}
	}
	if c := r.cell(colSupplement); strings.TrimSpace(c.text) != "" {
		if f, ok := parseAmount(c); ok {
			t.SpecificSupplement = &f
		} else {
			*unreadable++
		}
	}
	p.CivilServant = t
	return p, in.err
}
