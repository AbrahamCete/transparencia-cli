package rpt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// LandingPath is the portal page that links the national workbooks and the ministry pages.
	LandingPath = "/publicidad-activa/por-materias/organizacion-empleo/relaciones-puestos-trabajo"

	workbookDir = "/content/dam/transparencia_home/publicidadactiva/organizacionyempleo/rpt/actual/"

	// Workbooks of October 2026, used only when the landing page is gone or links none.
	fallbackPF = workbookDir + "total/261001-RPT-Tabla%20conjunta-PF.xlsx"
	fallbackPL = workbookDir + "total/261001-RPT-Tabla%20conjunta_PL.xlsx"
)

// Approved routes, in escaped form with uppercase hexadecimal digits.
var (
	ministryPageRoute = regexp.MustCompile(`^` + LandingPath + `/rpt-([a-z0-9]{1,20})$`)
	nationalRoute     = regexp.MustCompile(`^` + workbookDir + `total/([0-9]{6})-RPT-Tabla(?:%20|[-_])conjunta(?:%20|[-_])(PF|PL)\.xlsx$`)
	ministryRoute     = regexp.MustCompile(`^` + workbookDir + `((?:(?:[A-Za-z0-9_-]|%[0-9A-F]{2}){1,120}/){1,3})([0-9]{6})-RPT-([A-Z0-9]+(?:-[A-Z0-9]+){0,4})-(PF|PL)\.xlsx$`)
	hiddenSeparator   = regexp.MustCompile(`%(?:2F|5C|2E|7F|[01][0-9A-F])`)
)

// edition is one linked workbook.
type edition struct {
	path string
	date string // yyyy-mm-dd, from the file name
	kind string
	code string // body code in the file name; "" for national workbooks
	own  bool   // stored in the folder of the ministry itself, not in that of an agency
}

// parseEdition recognizes the address of a workbook.
func parseEdition(path string) (edition, bool) {
	if hiddenSeparator.MatchString(path) {
		return edition{}, false
	}
	var e edition
	var stamp, kind string
	if m := nationalRoute.FindStringSubmatch(path); m != nil {
		stamp, kind = m[1], m[2]
	} else if m := ministryRoute.FindStringSubmatch(path); m != nil && m[1] != "total/" {
		stamp, kind = m[2], m[4]
		e.own = strings.Count(m[1], "/") == 1
		for _, part := range strings.Split(m[3], "-") {
			if isAllASCIIDigits(part) {
				e.code = part
			}
		}
		if e.code == "" {
			return edition{}, false
		}
	} else {
		return edition{}, false
	}
	t, err := time.Parse("060102", stamp)
	if err != nil {
		return edition{}, false
	}
	e.path, e.date, e.kind = path, t.Format(time.DateOnly), strings.ToLower(kind)
	return e, true
}

// approvedRoute reports whether the client may request a URL: a known page or a workbook.
func approvedRoute(u *url.URL) bool {
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	p := normalizeEscapes(u.EscapedPath())
	if p == LandingPath || ministryPageRoute.MatchString(p) {
		return true
	}
	_, ok := parseEdition(p)
	return ok
}

// guardedTransport is the last check before the network: GET only and approved routes only.
type guardedTransport struct{ base http.RoundTripper }

func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || !approvedRoute(req.URL) {
		return nil, &nonRetryableError{err: &UpstreamError{Message: "refused a request outside of the approved RPT routes"}}
	}
	return t.base.RoundTrip(req)
}

var (
	invisibleHTML = regexp.MustCompile(`(?is)<!--.*?-->|<script\b.*?</script\s*>|<style\b.*?</style\s*>`)
	anchorHTML    = regexp.MustCompile(`(?is)<a\s([^>]*)>(.*?)</a\s*>`)
	hrefHTML      = regexp.MustCompile(`(?is)(?:^|\s)href\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	tagHTML       = regexp.MustCompile(`(?s)<[^>]*>`)
	updateNotice  = regexp.MustCompile(`Información actualizada a[^.<>]{4,60}`)
)

type link struct{ path, text string }

// pageLinks returns the links of a page that lead to an approved route, in page order.
func pageLinks(page []byte) []link {
	var out []link
	for _, m := range anchorHTML.FindAllSubmatch(invisibleHTML.ReplaceAll(page, nil), -1) {
		h := hrefHTML.FindSubmatch(m[1])
		if h == nil {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(html.UnescapeString(string(h[1]) + string(h[2]))))
		if err != nil || u.User != nil || !strings.HasPrefix(u.Path, "/") ||
			(u.Host != "" || u.Scheme != "") && u.Scheme+"://"+u.Host != DefaultBaseURL || !approvedRoute(u) {
			continue
		}
		text := html.UnescapeString(string(tagHTML.ReplaceAll(m[2], []byte(" "))))
		out = append(out, link{normalizeEscapes(u.EscapedPath()), strings.Join(strings.Fields(text), " ")})
	}
	return out
}

func checkPage(_ context.Context, body []byte) error {
	if !bytes.Contains(bytes.ToLower(body[:min(len(body), 4096)]), []byte("<html")) {
		return formatErrorf("it is not an HTML page")
	}
	return nil
}

func (c *Client) page(ctx context.Context, path, label string) (payload, bool, error) {
	return c.fetch(ctx, path, label, maxPage, checkPage)
}

// newest keeps the most recent workbook of each body, kind, and folder.
func newest(editions []edition) []edition {
	best := map[string]int{}
	var out []edition
	for _, e := range editions {
		key := e.kind + " " + e.code + " " + e.path[:strings.LastIndexByte(e.path, '/')]
		// The name between the date and the kind tells apart two workbooks of one folder.
		key += e.path[strings.LastIndexByte(e.path, '/')+7:]
		if i, ok := best[key]; ok {
			if e.date > out[i].date {
				out[i] = e
			}
			continue
		}
		best[key] = len(out)
		out = append(out, e)
	}
	return out
}

func pageEditions(links []link, national bool) []edition {
	var out []edition
	for _, l := range links {
		if e, ok := parseEdition(l.path); ok && (e.code == "") == national {
			out = append(out, e)
		}
	}
	return newest(out)
}

// nationalEditions returns the national workbooks of the given kinds. It falls back to
// fixed addresses only when the landing page no longer exists or has no usable link, and
// never when the portal blocks, fails, or cannot be reached.
func (c *Client) nationalEditions(ctx context.Context, kinds []string) ([]edition, []Warning, error) {
	var linked []edition
	p, _, err := c.page(ctx, LandingPath, "the RPT page")
	if err == nil {
		linked = pageEditions(pageLinks(p.body), true)
	} else if !isGone(err) {
		return nil, nil, err
	}
	var out []edition
	var warnings []Warning
	for _, kind := range kinds {
		var best edition
		for _, e := range linked {
			if e.kind == kind && e.date > best.date {
				best = e
			}
		}
		if best.path == "" {
			path := fallbackPF
			if kind == KindPL {
				path = fallbackPL
			}
			best, _ = parseEdition(path)
			warnings = append(warnings, Warning{"fallback_workbook", fmt.Sprintf("The portal page does not link a national %s workbook that this version recognizes, so the workbook of %s was read. A newer one may exist.", strings.ToUpper(kind), best.date)})
		}
		out = append(out, best)
	}
	return out, warnings, nil
}

// isGone reports a page or file that no longer exists.
func isGone(err error) bool {
	var up *UpstreamError
	return errors.As(err, &up) && (up.StatusCode == http.StatusNotFound || up.StatusCode == http.StatusGone)
}

// ministryPages returns the ministry pages that the landing page links, with their names.
func ministryPages(links []link) []link {
	var out []link
	for _, l := range links {
		if !ministryPageRoute.MatchString(l.path) {
			continue
		}
		i := slices.IndexFunc(out, func(o link) bool { return o.path == l.path })
		if i < 0 {
			out = append(out, l)
		} else if len(l.text) > len(out[i].text) {
			out[i].text = l.text
		}
	}
	return out
}

func pageAcronym(path string) string { return path[strings.LastIndexByte(path, '-')+1:] }

// job is one workbook to read. body filters its rows by the "Minis." column when not empty.
type job struct {
	edition
	national bool
	body     string
}

func (j job) label() string {
	if j.national {
		return "the national " + strings.ToUpper(j.kind) + " workbook"
	}
	return "the " + strings.ToUpper(j.kind) + " workbook of body " + j.code
}

type plan struct {
	jobs     []job
	warnings []Warning
	// pages are the portal pages of a body. They are the source when there are no jobs.
	pages []Source
	// unproven is set when nothing yet shows that the requested ministry exists.
	unproven bool
}

func kindsOf(kind string) []string {
	if kind == KindPF || kind == KindPL {
		return []string{kind}
	}
	return []string{KindPF, KindPL}
}

// plan selects the workbooks for a query. With a ministry it prefers the small workbooks of
// its portal pages, which together hold the same posts as the national ones.
func (c *Client) plan(ctx context.Context, kind, ministry string) (*plan, error) {
	kinds := kindsOf(kind)
	ministry = strings.TrimSpace(ministry)
	if ministry == "" {
		return c.nationalPlan(ctx, kinds, "")
	}
	var b *body
	if ministryCodeRe.MatchString(ministry) {
		if b = bodyByCode(ministry); b == nil {
			p, err := c.nationalPlan(ctx, kinds, ministry)
			if err == nil {
				p.unproven = true
			}
			return p, err
		}
	} else {
		var err error
		if b, err = findBody(ministry); err != nil {
			return nil, err
		}
		if b == nil {
			return c.unlistedPlan(ctx, kinds, ministry)
		}
	}
	return c.bodyPlan(ctx, kinds, b)
}

func (c *Client) nationalPlan(ctx context.Context, kinds []string, body string) (*plan, error) {
	editions, warnings, err := c.nationalEditions(ctx, kinds)
	if err != nil {
		return nil, err
	}
	p := &plan{warnings: warnings}
	for _, e := range editions {
		p.jobs = append(p.jobs, job{edition: e, national: true, body: body})
	}
	return p, nil
}

func (c *Client) bodyPlan(ctx context.Context, kinds []string, b *body) (*plan, error) {
	p := &plan{}
	var others []string
	linked := false // the pages still have a workbook that belongs to this body
	for _, name := range b.pages {
		path := LandingPath + "/rpt-" + name
		page, cached, err := c.page(ctx, path, "the portal page of "+strings.ToUpper(name))
		if isGone(err) {
			linked = false
			break
		}
		if err != nil {
			return nil, err
		}
		p.pages = append(p.pages, c.source("Relaciones de Puestos de Trabajo, portal page of "+strings.ToUpper(name), path, page, cached))
		for _, e := range pageEditions(pageLinks(page.body), false) {
			mine := e.code == b.code || slices.Contains(b.files, e.code)
			linked = linked || mine
			if other := bodyByCode(e.code); !mine && other != nil {
				// Another body with its own rows. Workbooks with unknown codes are read,
				// because some hold posts of this body.
				if s := other.code + " " + other.name; b.ministry && !slices.Contains(others, s) {
					others = append(others, s)
				}
				continue
			}
			if slices.Contains(kinds, e.kind) {
				p.jobs = append(p.jobs, job{edition: e, body: b.code})
			}
		}
	}
	if !linked {
		fallback, err := c.nationalPlan(ctx, kinds, b.code)
		if err != nil {
			return nil, err
		}
		fallback.unproven = true
		fallback.warnings = append(fallback.warnings, Warning{"ministry_page_changed", "The portal pages no longer link a workbook of body " + b.code + " " + b.name + ", so the national workbooks were read."})
		return fallback, nil
	}
	for _, kind := range kinds {
		if !slices.ContainsFunc(p.jobs, func(j job) bool { return j.kind == kind }) {
			p.warnings = append(p.warnings, Warning{"no_workbook", fmt.Sprintf("The portal links no %s workbook for body %s %s.", strings.ToUpper(kind), b.code, b.name)})
		}
	}
	if len(others) > 0 {
		p.warnings = append(p.warnings, Warning{"attached_bodies_excluded", "Only posts of body " + b.code + " " + b.name + " are included. The same portal page has separate workbooks for: " + strings.Join(others, "; ") + ". Query them by code."})
	}
	return p, nil
}

// unlistedPlan looks for a ministry that is not in the table, such as one created after
// this version, among the pages that the portal links.
func (c *Client) unlistedPlan(ctx context.Context, kinds []string, name string) (*plan, error) {
	landing, _, err := c.page(ctx, LandingPath, "the RPT page")
	if err != nil {
		return nil, err
	}
	var found []link
	words := significantWords(name)
	for _, l := range ministryPages(pageLinks(landing.body)) {
		if pageAcronym(l.path) == foldText(name) || matchesWords(words, foldText(l.text)) {
			found = append(found, l)
		}
	}
	if len(found) == 0 {
		return nil, &NotFoundError{Message: "no ministry or body of the job catalogue matches that name; use an RPT body code (such as 50244), acronym (such as MAPA), or name (DIR3 codes from active publicity do not apply here)"}
	}
	if len(found) > 1 {
		return nil, &ValidationError{Message: fmt.Sprintf("ministry matches %d portal pages; use a longer name", len(found))}
	}
	page, _, err := c.page(ctx, found[0].path, "the portal page of the ministry")
	if err != nil {
		return nil, err
	}
	p := &plan{}
	for _, e := range pageEditions(pageLinks(page.body), false) {
		if e.own && slices.Contains(kinds, e.kind) {
			p.jobs = append(p.jobs, job{edition: e})
		}
	}
	if len(p.jobs) == 0 {
		return nil, &NotFoundError{Message: "the portal page of that ministry links no workbook of the requested kind"}
	}
	p.warnings = []Warning{{"unlisted_ministry", "This version does not know the ministry, so every post in the workbooks of its portal page is included."}}
	return p, nil
}
