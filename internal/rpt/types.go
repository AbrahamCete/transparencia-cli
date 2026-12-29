// Package rpt implements a hardened, strictly read-only client for the job catalogues
// (Relaciones de Puestos de Trabajo) of Spain's Central Administration, which the
// Transparency Portal publishes every quarter as XLSX workbooks.
package rpt

import (
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/portal"
)

const (
	// DefaultBaseURL is the official origin of the Transparency Portal.
	DefaultBaseURL = "https://transparencia.gob.es"

	// DefaultTimeout bounds one command or tool call. It leaves room for both national
	// workbooks, 36 MB in total.
	DefaultTimeout = 90 * time.Second

	// UserAgent is the honest descriptive User-Agent sent with every request.
	UserAgent = "transparencia-cli/0.1 (+https://github.com/AbrahamCete/transparencia-cli)"

	// AttributionText is the citation that the reuse conditions propose.
	AttributionText = "Origen de los datos: Portal de la Transparencia de la Administración General del Estado"
	// LegalNoticeURL has the reuse conditions.
	LegalNoticeURL = "https://transparencia.gob.es/utilidades/aviso-legal/reutilizacion"

	// StatusNoticeURL is the page that explains the status column.
	StatusNoticeURL = DefaultBaseURL + LandingPath + "/mas-info-rpt"
	// StatusNotice is the official explanation of the status column, word for word.
	StatusNotice = "La columna de estado pretende simplificar la información ofrecida al ciudadano, por lo que no se corresponde estrictamente con situaciones jurídicas. La calificación de un puesto como vacante tampoco es objeto de actualización y no excluye que a la fecha de extracción de datos dicho puesto esté comprometido o se prevea su compromiso en algún procedimiento de provisión o en una modificación de la relación de puestos de trabajo."

	// TransportLocalLoopbackOverride marks responses obtained through TRANSPARENCIA_BASE_URL.
	TransportLocalLoopbackOverride = "local_loopback_override"
)

// Kinds of staff. Each has its own workbook with its own columns.
const (
	KindPF  = "pf" // personal funcionario: civil servants
	KindPL  = "pl" // personal laboral: labour staff
	KindAll = "all"
)

// Status values of a post, as published.
const (
	StatusVacant    = "V"
	StatusNotVacant = "NV"
)

// Accepted values, shared by validation and the MCP schemas.
var (
	Kinds           = []string{KindPF, KindPL, KindAll}
	Statuses        = []string{StatusVacant, StatusNotVacant}
	StatsDimensions = []string{"ministry", "province", "level", "group"}
)

// Source exposes provenance and attribution. The dates of a workbook come from inside it
// and never from its link.
type Source struct {
	Attribution    string  `json:"attribution"`
	Dataset        string  `json:"dataset"`
	LegalNotice    string  `json:"legal_notice"`
	URL            string  `json:"url"`
	SnapshotDate   *string `json:"snapshot_date"`   // "F.Vigencia"
	ExtractionDate *string `json:"extraction_date"` // "F.Extracción"
	LastModified   *string `json:"last_modified"`
	RetrievedAt    string  `json:"retrieved_at"`
	ValidatedAt    string  `json:"validated_at"`
	Cached         bool    `json:"cached"`
	Transport      string  `json:"transport,omitempty"`
}

// Warning is a structured data-quality caveat.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Ref is a published code with its published name.
type Ref struct {
	Code string  `json:"code"`
	Name *string `json:"name"`
}

// Place is a published location.
type Place struct {
	Country  *Ref `json:"country"`
	Province *Ref `json:"province"`
	Locality *Ref `json:"locality"`
}

// Post is one post of the catalogue. Exactly one of CivilServant and Labour is set, because
// the two workbooks have different columns.
type Post struct {
	Kind         string             `json:"kind"`
	Code         string             `json:"code"`
	Title        *string            `json:"title"`
	ShortTitle   *string            `json:"short_title,omitempty"`
	Ministry     Ref                `json:"ministry"`
	Centre       *Ref               `json:"directive_centre"`
	Unit         *Ref               `json:"unit"`
	Location     Place              `json:"unit_location"`
	Residence    *Place             `json:"residence_requirement,omitempty"`
	CivilServant *CivilServantTerms `json:"civil_servant,omitempty"`
	Labour       *LabourTerms       `json:"labour,omitempty"`
	Observations *string            `json:"observations"`
	Status       string             `json:"status"`
}

// CivilServantTerms holds the columns that only the PF workbook has.
type CivilServantTerms struct {
	Level              *int     `json:"level"`
	SpecificSupplement *float64 `json:"specific_supplement_eur"`
	PostType           *string  `json:"post_type"`
	Provision          *string  `json:"provision"`
	Administration     *string  `json:"administration"`
	Group              *string  `json:"group"`
	Bodies             *string  `json:"bodies"`
	Degrees            *string  `json:"degrees"`
	Training           *string  `json:"training"`
}

// LabourTerms holds the columns that only the PL workbook has. The supplements are texts
// that mix keys and amounts.
type LabourTerms struct {
	Group              *string `json:"professional_group"`
	Specialty          *string `json:"professional_specialty"`
	Family             *string `json:"professional_family"`
	Category           *string `json:"category"`
	FunctionalArea     *string `json:"functional_area"`
	LabourSpecialty    *string `json:"labour_specialty"`
	SingularSupplement *string `json:"singular_supplement"`
	ScheduleSupplement *string `json:"schedule_supplement"`
	WorkingDay         *string `json:"working_day"`
	Degrees            *string `json:"degrees"`
	Training           *string `json:"training"`
}

// Counts counts posts by published status.
type Counts struct {
	Posts        int `json:"posts"`
	MarkedVacant int `json:"marked_vacant"`
	NotVacant    int `json:"not_vacant"`
	OtherStatus  int `json:"other_status,omitempty"`
}

func (c *Counts) add(status string) {
	c.Posts++
	switch status {
	case StatusVacant:
		c.MarkedVacant++
	case StatusNotVacant:
		c.NotVacant++
	default:
		c.OtherStatus++
	}
}

// KindCounts splits counts by kind. A kind that was not read is nil, not zero.
type KindCounts struct {
	PF *Counts `json:"pf"`
	PL *Counts `json:"pl"`
}

func (k *KindCounts) of(kind string) *Counts {
	p := &k.PF
	if kind == KindPL {
		p = &k.PL
	}
	if *p == nil {
		*p = &Counts{}
	}
	return *p
}

// SearchQuery selects posts. Zero values mean "no filter".
type SearchQuery struct {
	Kind     string
	Ministry string
	Province string
	Level    int
	Group    string
	Status   string
	Query    string
	Limit    int
}

// SearchResult holds the first posts that match, in workbook order.
type SearchResult struct {
	Matched   Counts     `json:"matched"`
	ByKind    KindCounts `json:"matched_by_kind"`
	Returned  int        `json:"returned"`
	Truncated bool       `json:"truncated"`
	Posts     []Post     `json:"posts"`
	Warnings  []Warning  `json:"warnings"`
	Sources   []Source   `json:"sources"`
}

// PostQuery selects one post code. A few codes exist in both workbooks.
type PostQuery struct {
	Code     string
	Kind     string
	Ministry string
}

// PostResult holds the posts with one code: one, or one of each kind.
type PostResult struct {
	Posts    []Post    `json:"posts"`
	Warnings []Warning `json:"warnings"`
	Sources  []Source  `json:"sources"`
}

// VacancyQuery selects posts to count. Zero values mean "no filter".
type VacancyQuery struct {
	Kind     string
	Ministry string
	Province string
}

// Group is one line of a breakdown. Key is nil for posts without a published value.
type Group struct {
	Key  *string `json:"key"`
	Name *string `json:"name,omitempty"`
	Kind string  `json:"kind,omitempty"`
	Counts
}

// VacancyResult counts posts by published status.
type VacancyResult struct {
	Total      Counts     `json:"total"`
	ByKind     KindCounts `json:"by_kind"`
	ByMinistry []Group    `json:"by_ministry"`
	ByProvince []Group    `json:"by_province"`
	Warnings   []Warning  `json:"warnings"`
	Sources    []Source   `json:"sources"`
}

// StatsResult is a national breakdown by one dimension.
type StatsResult struct {
	By       string     `json:"by"`
	Total    Counts     `json:"total"`
	ByKind   KindCounts `json:"by_kind"`
	Groups   []Group    `json:"groups"`
	Warnings []Warning  `json:"warnings"`
	Sources  []Source   `json:"sources"`
}

// KeysQuery selects lines of the key sheets. An empty code selects all of them.
type KeysQuery struct {
	Code     string
	Kind     string
	Ministry string
}

// Key is one line of a key sheet. The same code can have several meanings, one per section.
type Key struct {
	Kind        string `json:"kind"`
	Section     string `json:"section"`
	Code        string `json:"code,omitempty"` // empty for explanatory lines
	Description string `json:"description"`
	// OutOfOrder marks lines below a repeated heading, whose section is probably wrong.
	OutOfOrder bool `json:"section_out_of_order,omitempty"`
}

// KeysResult holds lines of the key sheets.
type KeysResult struct {
	Keys     []Key     `json:"keys"`
	Warnings []Warning `json:"warnings"`
	Sources  []Source  `json:"sources"`
}

// WorkbookLink is a national workbook that the portal links. LinkDate comes from its name.
type WorkbookLink struct {
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	LinkDate string `json:"link_date"`
}

// MinistryPage is a portal page with the workbooks of a ministry or authority.
type MinistryPage struct {
	Acronym string `json:"acronym"`
	Name    string `json:"name"`
	URL     string `json:"url"`
}

// InfoResult describes what the portal publishes now.
type InfoResult struct {
	UpdateNotice *string        `json:"update_notice"` // as published on the page
	Workbooks    []WorkbookLink `json:"national_workbooks"`
	Ministries   []MinistryPage `json:"ministry_pages"`
	Warnings     []Warning      `json:"warnings"`
	Sources      []Source       `json:"sources"`
}

// The errors are those of the portal package, so that callers classify the failures of both
// clients in one place.
type (
	// ValidationError indicates invalid CLI/MCP input or configuration (exit code 2).
	ValidationError = portal.ValidationError
	// NotFoundError indicates an unknown post, key, or ministry (exit code 3).
	NotFoundError = portal.NotFoundError
	// UpstreamError indicates an upstream, network, or response failure (exit code 1).
	UpstreamError = portal.UpstreamError
)
