package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/AbrahamCete/transparencia-cli/internal/portal"
	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

func writeJSON(ctx context.Context, w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeBytesContext(ctx, w, safe.WireEscapeJSON(buf.Bytes()))
}

// humanWriter builds terminal output. Every field is sanitized on its own, so that an
// unterminated escape sequence cannot hide the fields after it.
type humanWriter struct{ buf bytes.Buffer }

func (h *humanWriter) line(format string, args ...any) {
	clean := make([]any, len(args))
	for i, arg := range args {
		if s, ok := arg.(string); ok {
			arg = safe.SanitizeText(s)
		}
		clean[i] = arg
	}
	// The second pass covers arguments of other types.
	h.buf.WriteString(safe.SanitizeText(fmt.Sprintf(format, clean...)))
	h.buf.WriteByte('\n')
}

func (h *humanWriter) page(p portal.Page) {
	h.line("Matched: %d  Returned: %d  Offset: %d", p.TotalMatched, p.Returned, p.Offset)
	if p.NextOffset != nil {
		h.line("Next page: --offset %d", *p.NextOffset)
	}
}

func (h *humanWriter) warnings(warnings []portal.Warning) {
	for _, w := range warnings {
		h.line("Warning [%s]: %s", w.Code, w.Message)
	}
}

func (h *humanWriter) footer(p portal.Provenance) {
	h.warnings(p.Warnings)
	if len(p.Sources) == 0 {
		return
	}
	last := p.Sources[len(p.Sources)-1]
	h.line("Source: %s. Retrieved: %s. Reuse conditions: %s", last.Attribution, last.RetrievedAt, last.LegalNotice)
	if last.Transport == portal.TransportLocalLoopbackOverride {
		h.line("Notice: TRANSPARENCIA_BASE_URL loopback override active; data was fetched from a local loopback server, not from the Portal de la Transparencia.")
	}
}

// textOr returns a sanitized text, so that callers can join it with other fields.
func textOr(p *string) string {
	if p == nil {
		return "N/A"
	}
	return safe.SanitizeText(*p)
}

// euros returns an amount with two decimals.
func euros(p *float64) string {
	if p == nil {
		return "N/A"
	}
	return strconv.FormatFloat(*p, 'f', 2, 64) + " EUR"
}

func renderCategories(h *humanWriter, r *portal.CategoriesResult) {
	h.line("Supported categories (one export holds at most %d rows):", r.ExportCap)
	for _, c := range r.Categories {
		note := ""
		if !c.FitsOneExport {
			note = " (needs filters for a complete result)"
		}
		h.line("  %-15s %6d records%s: %s [%s]", c.Command, c.PortalTotal, note, c.Description, c.PortalCategory)
	}
	h.line("Left out on purpose:")
	for _, e := range r.Excluded {
		h.line("  %s: %s", e.PortalCategory, e.Reason)
	}
	h.footer(r.Provenance)
}

func renderMinistries(h *humanWriter, r *portal.MinistriesResult) {
	h.line("Values of --ministry (name, or any of the DIR3 codes):")
	for _, m := range r.Ministries {
		h.line("  %s [%s]", m.Name, strings.Join(m.Codes, ", "))
	}
	h.footer(r.Provenance)
}

func renderResult[T any](h *humanWriter, r *portal.Result[T], row func(*humanWriter, T)) {
	state := "complete"
	if r.Truncated {
		state = "INCOMPLETE"
	}
	h.line("Portal total: %d  Exported: %d (%s)", r.PortalTotal, r.ExportedRows, state)
	if term := r.Filters.PortalTerm; term != "" {
		h.line("Preselected by the portal's own search for \"%s\" from %d records", term, r.BasePortalTotal)
	}
	if m := r.Filters.Ministry; m != nil {
		h.line("Ministry: %s", m.Name)
	}
	h.page(r.Page)
	for _, item := range r.Rows {
		row(h, item)
	}
	h.footer(r.Provenance)
}

func salaryRow(h *humanWriter, s portal.Salary) {
	year := "N/A"
	if s.Year != nil {
		year = strconv.Itoa(*s.Year)
	}
	h.line("  %s  %15s  %s (%s; %s)", year, euros(s.Amount), textOr(s.Position), textOr(s.Body), textOr(s.Ministry))
}

func agreementRow(h *humanWriter, a portal.Agreement) {
	state := "status N/A"
	if a.Active != nil {
		state = "not active"
		if *a.Active {
			state = "active"
		}
	}
	h.line("  [%s; %s] %s (%s)", textOr(a.Type), state, textOr(a.Title), textOr(a.Ministry))
}

func authorisationRow(h *humanWriter, a portal.Authorisation) {
	h.line("  %s  %s: %s (left %s on %s; %s)", textOr(a.AuthorisedDate), textOr(a.Name), textOr(a.Company), textOr(a.Position), textOr(a.LeftOffice), textOr(a.Ministry))
}

func severanceRow(h *humanWriter, s portal.Severance) {
	h.line("  %s, %s (%s): %s in total, %s per month, paid from %s to %s, left office on %s", textOr(s.Name), textOr(s.Position), textOr(s.Ministry),
		euros(s.Total), euros(s.Monthly), textOr(s.Start), textOr(s.End), textOr(s.LeftOffice))
}
