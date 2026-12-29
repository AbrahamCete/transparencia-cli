// Package portal implements a hardened, strictly read-only client for the search exports of
// the Portal de la Transparencia, the transparency portal of the Spanish central government.
package portal

import "time"

const (
	// DefaultBaseURL is the official origin.
	DefaultBaseURL = "https://transparencia.gob.es"

	// DefaultTimeout bounds one command or tool call.
	DefaultTimeout = 90 * time.Second

	// UserAgent is the honest descriptive User-Agent sent with every request.
	UserAgent = "transparencia-cli/0.1 (+https://github.com/AbrahamCete/transparencia-cli)"

	// AttributionText is the citation that the reuse conditions ask for.
	AttributionText = "Origen de los datos: Portal de la Transparencia de la Administración General del Estado"
	// LegalNoticeURL has the reuse conditions.
	LegalNoticeURL = "https://transparencia.gob.es/utilidades/aviso-legal/reutilizacion"

	// TransportLocalLoopbackOverride marks responses obtained through TRANSPARENCIA_BASE_URL.
	TransportLocalLoopbackOverride = "local_loopback_override"

	// ExportCap is the largest export that the portal allows. A request for one more row gets
	// an HTTP 500 response.
	ExportCap = 2000
)

// Source exposes provenance and attribution for one request.
type Source struct {
	Attribution string `json:"attribution"`
	Dataset     string `json:"dataset"`
	LegalNotice string `json:"legal_notice"`
	URL         string `json:"url"`
	RetrievedAt string `json:"retrieved_at"`
	Cached      bool   `json:"cached"`
	Transport   string `json:"transport,omitempty"`
}

// Warning is a structured data-quality caveat.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Warning codes.
const (
	WarnTruncated        = "truncated"
	WarnRowCount         = "row_count_mismatch"
	WarnPortalTextSearch = "portal_text_search"
	WarnUnstableExport   = "unstable_export"
	WarnMinistryGap      = "ministry_filter_gap"
	WarnFilterMismatch   = "filter_mismatch"
	WarnUnreadable       = "unreadable_cells"
)

// Provenance ends every result.
type Provenance struct {
	Warnings []Warning `json:"warnings"`
	Sources  []Source  `json:"sources"`
}

// Page describes the returned slice of all matching rows.
type Page struct {
	TotalMatched int  `json:"total_matched"`
	Offset       int  `json:"offset"`
	Limit        int  `json:"limit"`
	Returned     int  `json:"returned"`
	NextOffset   *int `json:"next_offset"`
}

// paginate returns one page of rows with its description.
func paginate[T any](rows []T, limit, offset int) (Page, []T) {
	start := min(offset, len(rows))
	page := append([]T{}, rows[start:min(start+limit, len(rows))]...)
	p := Page{TotalMatched: len(rows), Offset: offset, Limit: limit, Returned: len(page)}
	if next := start + len(page); len(page) > 0 && next < len(rows) {
		p.NextOffset = &next
	}
	return p, page
}

// Query selects rows of one category. Zero values mean "no filter".
type Query struct {
	Ministry string // name or DIR3 code
	Year     int    // only salaries
	Active   *bool  // only agreements
	Text     string // whole words in any published column
	Company  string // whole words in the company column, only authorisations
	Limit    int
	Offset   int
}

// Ministry is one department of the portal's own filter with the DIR3 codes of the
// department and its predecessors.
type Ministry struct {
	Name  string   `json:"name"`
	Codes []string `json:"codes"`
}

// Filters echoes the filters of a result.
type Filters struct {
	Ministry *Ministry `json:"ministry"`
	Year     *int      `json:"year,omitempty"`
	Active   *bool     `json:"active,omitempty"`
	Text     string    `json:"query,omitempty"`
	Company  string    `json:"company,omitempty"`
	// PortalTerm is the word that the portal's own search used to preselect rows. If the word
	// has several spellings, such as "león leon", the portal found the records with any of them.
	PortalTerm string `json:"portal_search_term,omitempty"`
}

// Coverage says how much of the portal's data a result is based on.
type Coverage struct {
	// PortalTotal is the number of records that the portal reports for the filters that it
	// applies itself: ministry, year, active, and portal_search_term.
	PortalTotal int `json:"portal_total"`
	// BasePortalTotal is the same number before the preselection by portal_search_term.
	BasePortalTotal int  `json:"base_portal_total"`
	ExportedRows    int  `json:"exported_rows"`
	Truncated       bool `json:"truncated"`
}

// Result is a page of rows of one category.
type Result[T any] struct {
	Category string  `json:"category"`
	Filters  Filters `json:"filters"`
	Coverage
	Page
	Rows []T `json:"rows"`
	Provenance
}

// Salary is the gross annual pay of one senior post. The portal publishes posts, not names.
type Salary struct {
	Position *string  `json:"position"`
	Body     *string  `json:"body"`
	Ministry *string  `json:"ministry"`
	Amount   *float64 `json:"gross_annual_pay_eur"`
	Year     *int     `json:"year"`
}

// Agreement is one agreement between public bodies, or with third parties.
type Agreement struct {
	Title    *string `json:"title"`
	Ministry *string `json:"ministry"`
	Type     *string `json:"type"`
	Active   *bool   `json:"active"`
}

// Authorisation allows a former senior official to take up a private activity.
type Authorisation struct {
	Name           *string `json:"name"`
	Position       *string `json:"former_position"`
	Ministry       *string `json:"ministry"`
	LeftOffice     *string `json:"left_office_date"`
	Company        *string `json:"company_or_activity"`
	AuthorisedDate *string `json:"authorisation_date"`
}

// Severance is the compensation that a former senior official received after leaving office.
type Severance struct {
	Name       *string  `json:"name"`
	Ministry   *string  `json:"ministry"`
	Position   *string  `json:"former_position"`
	LeftOffice *string  `json:"left_office_date"`
	Start      *string  `json:"payment_start_date"`
	End        *string  `json:"payment_end_date"` // nil when the portal gives none
	Monthly    *float64 `json:"monthly_amount_eur"`
	Total      *float64 `json:"total_received_eur"`
}

// CategoryInfo describes one supported category.
type CategoryInfo struct {
	Command        string `json:"command"`
	PortalCategory string `json:"portal_category"`
	Description    string `json:"description"`
	PortalTotal    int    `json:"portal_total"`
	FitsOneExport  bool   `json:"fits_one_export"`
}

// ExcludedCategory is a category of the portal that this tool leaves out on purpose.
type ExcludedCategory struct {
	PortalCategory string `json:"portal_category"`
	Reason         string `json:"reason"`
}

// CategoriesResult lists the categories with their current totals.
type CategoriesResult struct {
	ExportCap  int                `json:"export_cap"`
	Categories []CategoryInfo     `json:"categories"`
	Excluded   []ExcludedCategory `json:"excluded"`
	Provenance
}

// MinistriesResult lists the values of the ministry filter.
type MinistriesResult struct {
	Ministries []Ministry `json:"ministries"`
	Provenance
}

// ValidationError indicates invalid CLI/MCP input or configuration (exit code 2).
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// NotFoundError indicates that the portal has no such ministry (exit code 3).
type NotFoundError struct{ Message string }

func (e *NotFoundError) Error() string { return e.Message }

// UpstreamError indicates an upstream, network, or response failure (exit code 1).
type UpstreamError struct {
	StatusCode int
	Blocked    bool
	RetryAfter string
	Message    string
}

func (e *UpstreamError) Error() string { return e.Message }
