package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

func (h *humanWriter) rptFooter(warnings []rpt.Warning, sources []rpt.Source) {
	for _, w := range warnings {
		h.line("Warning [%s]: %s", w.Code, w.Message)
	}
	for _, src := range sources {
		h.line("Source: %s. %s. Data date: %s. Extracted: %s. Last-Modified: %s. Reuse conditions: %s",
			src.Attribution, src.Dataset, textOr(src.SnapshotDate), textOr(src.ExtractionDate), textOr(src.LastModified), src.LegalNotice)
	}
	if len(sources) == 0 { // a query without any workbook, such as a body without labour staff
		h.line("Source: %s. Reuse conditions: %s", rpt.AttributionText, rpt.LegalNoticeURL)
	}
	if len(sources) > 0 && sources[0].Transport == rpt.TransportLocalLoopbackOverride {
		h.line("Notice: TRANSPARENCIA_BASE_URL loopback override active; data was fetched from a local loopback server, not from the Transparency Portal.")
	}
}

func refOr(r *rpt.Ref) string {
	if r == nil {
		return "N/A"
	}
	return strings.TrimSpace(safe.SanitizeText(r.Code) + " " + textOr(r.Name))
}

func place(p rpt.Place) string {
	var parts []string
	for _, r := range []*rpt.Ref{p.Locality, p.Province, p.Country} {
		if r != nil {
			parts = append(parts, textOr(r.Name))
		}
	}
	if len(parts) == 0 {
		return "N/A"
	}
	return strings.Join(parts, ", ")
}

func levelOr(p *int) string {
	if p == nil {
		return "N/A"
	}
	return strconv.Itoa(*p)
}

func status(s string) string {
	switch s {
	case rpt.StatusVacant:
		return "V (marked vacant; not an open job offer)"
	case rpt.StatusNotVacant:
		return "NV (not vacant)"
	}
	return s
}

func counts(c rpt.Counts) string {
	s := fmt.Sprintf("%d posts, %d marked V, %d NV", c.Posts, c.MarkedVacant, c.NotVacant)
	if c.OtherStatus > 0 {
		s += fmt.Sprintf(", %d other", c.OtherStatus)
	}
	return s
}

func (h *humanWriter) kinds(k rpt.KindCounts) {
	if k.PF != nil {
		h.line("  civil servants (pf): %s", counts(*k.PF))
	}
	if k.PL != nil {
		h.line("  labour staff (pl):   %s", counts(*k.PL))
	}
}

func renderRPTSearch(h *humanWriter, r *rpt.SearchResult) {
	h.line("Matched: %s. Shown: %d", counts(r.Matched), r.Returned)
	h.kinds(r.ByKind)
	for _, p := range r.Posts {
		terms := ""
		if t := p.CivilServant; t != nil {
			terms = "level " + levelOr(t.Level) + " | specific supplement " + euros(t.SpecificSupplement) + " | group " + textOr(t.Group)
		} else if t := p.Labour; t != nil {
			terms = "professional group " + textOr(t.Group) + " | specialty " + textOr(t.Specialty)
		}
		h.line("  %s [%s] %s | %s", p.Code, p.Kind, textOr(p.Title), status(p.Status))
		h.line("      %s | %s | %s", textOr(p.Ministry.Name), refOr(p.Unit), place(p.Location))
		h.line("      %s", terms)
	}
	h.rptFooter(r.Warnings, r.Sources)
}

func (h *humanWriter) field(name string, value string) { h.line("  %-24s %s", name+":", value) }

func renderRPTPost(h *humanWriter, r *rpt.PostResult) {
	for _, p := range r.Posts {
		h.line("Post %s [%s] %s", p.Code, p.Kind, textOr(p.Title))
		h.field("Status", status(p.Status))
		h.field("Ministry or body", refOr(&p.Ministry))
		h.field("Directive centre", refOr(p.Centre))
		h.field("Unit", refOr(p.Unit))
		h.field("Unit location", place(p.Location))
		if p.Residence != nil {
			h.field("Residence requirement", place(*p.Residence))
		}
		if t := p.CivilServant; t != nil {
			h.field("Level", levelOr(t.Level))
			h.field("Specific supplement", euros(t.SpecificSupplement))
			h.field("Post type", textOr(t.PostType))
			h.field("Provision", textOr(t.Provision))
			h.field("Administration", textOr(t.Administration))
			h.field("Group", textOr(t.Group))
			h.field("Bodies", textOr(t.Bodies))
			h.field("Degrees", textOr(t.Degrees))
			h.field("Training", textOr(t.Training))
		}
		if t := p.Labour; t != nil {
			h.field("Professional group", textOr(t.Group))
			h.field("Professional specialty", textOr(t.Specialty))
			h.field("Professional family", textOr(t.Family))
			h.field("Category", textOr(t.Category))
			h.field("Functional area", textOr(t.FunctionalArea))
			h.field("Labour specialty", textOr(t.LabourSpecialty))
			h.field("Singular supplement", textOr(t.SingularSupplement))
			h.field("Schedule supplement", textOr(t.ScheduleSupplement))
			h.field("Working day", textOr(t.WorkingDay))
			h.field("Degrees", textOr(t.Degrees))
			h.field("Training", textOr(t.Training))
		}
		h.field("Observations", textOr(p.Observations))
	}
	h.rptFooter(r.Warnings, r.Sources)
}

func (h *humanWriter) groups(groups []rpt.Group) {
	for _, g := range groups {
		name := "(not published)"
		if g.Key != nil {
			name = textOr(g.Key)
		}
		if g.Kind != "" {
			name = "[" + g.Kind + "] " + name
		}
		if g.Name != nil {
			name += " " + textOr(g.Name)
		}
		h.line("  %s: %s", name, counts(g.Counts))
	}
}

func renderRPTVacancies(h *humanWriter, r *rpt.VacancyResult) {
	h.line("Total: %s", counts(r.Total))
	h.kinds(r.ByKind)
	h.line("By ministry or body:")
	h.groups(r.ByMinistry)
	h.line("By province of the unit:")
	h.groups(r.ByProvince)
	h.rptFooter(r.Warnings, r.Sources)
}

func renderRPTStats(h *humanWriter, r *rpt.StatsResult) {
	h.line("Total: %s", counts(r.Total))
	h.kinds(r.ByKind)
	h.line("By %s:", r.By)
	h.groups(r.Groups)
	h.rptFooter(r.Warnings, r.Sources)
}

func renderRPTKeys(h *humanWriter, r *rpt.KeysResult) {
	section := ""
	for _, k := range r.Keys {
		if s := "[" + k.Kind + "] " + k.Section; s != section {
			section = s
			h.line("%s", s)
		}
		if k.Code == "" {
			h.line("  %s", k.Description)
			continue
		}
		h.line("  %-10s %s", k.Code, k.Description)
	}
	h.rptFooter(r.Warnings, r.Sources)
}

func renderRPTInfo(h *humanWriter, r *rpt.InfoResult) {
	h.line("Relaciones de Puestos de Trabajo. Portal notice: %s", textOr(r.UpdateNotice))
	for _, w := range r.Workbooks {
		h.line("  national %s workbook, link date %s: %s", w.Kind, w.LinkDate, w.URL)
	}
	h.line("Ministries and authorities with their own page:")
	for _, m := range r.Ministries {
		h.line("  %-7s %s", m.Acronym, m.Name)
	}
	h.rptFooter(r.Warnings, r.Sources)
}
