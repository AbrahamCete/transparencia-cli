package portal

import (
	"context"
	"encoding/json"
	"html"
	"regexp"
	"strconv"
	"strings"
)

// searchPage is what the tool needs from a search page of about 0.6 MB. Only this summary is
// cached.
type searchPage struct {
	Total      int        `json:"total"`
	Ministries []Ministry `json:"ministries"`
}

const maxMinistries = 200

var (
	exportLinkRe = regexp.MustCompile(`expTab\.htm\?claveDescripcion=[^"<>]{0,200}&(?:amp;)?inputEncode=([A-Za-z0-9+/=]+)&(?:amp;)?nResultados=([0-9]{1,9})"`)
	headingRe    = regexp.MustCompile(`>\s*([0-9]{1,9})\s+Resultados? encontrados?\s`) // a search term may follow
	noResultsRe  = regexp.MustCompile(`No se han encontrado resultados para la b(?:ú|&uacute;)squeda`)
	ministryRe   = regexp.MustCompile(`id="departamento_seleccionado\.([A-Z0-9,]{1,400})"\s+type="checkbox"\s+name="([A-Z0-9,]{1,400})"[^<>]{0,200}/?>\s*<span\s+class="fmf-lbl-description">([^<>]{1,300})</span>`)
	dir3Re       = regexp.MustCompile(`^[A-Z]{1,2}[0-9]{7,8}$`)
)

// parseSearchPage reads the true number of results. The heading and the export link both have
// it, and they must agree. An empty search has neither, but a message instead.
func parseSearchPage(body []byte, sel selection) (*searchPage, error) {
	p := &searchPage{Ministries: []Ministry{}}
	for _, m := range ministryRe.FindAllSubmatch(body, maxMinistries) {
		codes := strings.Split(string(m[1]), ",")
		for _, c := range codes {
			if !dir3Re.MatchString(c) || string(m[1]) != string(m[2]) {
				return nil, formatErrorf("the ministry filter has another layout")
			}
		}
		p.Ministries = append(p.Ministries, Ministry{Name: strings.Join(strings.Fields(html.UnescapeString(string(m[3]))), " "), Codes: codes})
	}
	if len(p.Ministries) == 0 {
		return nil, formatErrorf("it has no ministry filter")
	}
	links, headings := exportLinkRe.FindAllSubmatch(body, 3), headingRe.FindAllSubmatch(body, 3)
	if len(links) == 0 && len(headings) == 0 && noResultsRe.Match(body) {
		return p, nil
	}
	if len(links) != 1 || len(headings) != 1 || string(links[0][2]) != string(headings[0][1]) {
		return nil, formatErrorf("it does not state one unambiguous number of results")
	}
	if !sel.appliedTo(string(links[0][1])) {
		return nil, formatErrorf("the portal did not apply the requested filters")
	}
	var err error
	if p.Total, err = strconv.Atoi(string(links[0][2])); err != nil || p.Total < 1 {
		return nil, formatErrorf("it does not state a valid number of results")
	}
	return p, nil
}

// lookup returns the total of a selection, and the source of that figure.
func (c *Client) lookup(ctx context.Context, sel selection) (*searchPage, Source, error) {
	label := "the search page of " + sel.cat.portal
	path := sel.pagePath()
	p, cached, err := c.fetch(ctx, path, label, maxPageBytes, func(_ context.Context, body []byte) ([]byte, error) {
		page, err := parseSearchPage(body, sel)
		if err != nil {
			return nil, err
		}
		return json.Marshal(page)
	})
	if err != nil {
		return nil, Source{}, err
	}
	var page searchPage
	if err := json.Unmarshal(p.body, &page); err != nil {
		return nil, Source{}, err
	}
	return &page, c.source("Search page: "+sel.cat.title, path, p, cached), nil
}
