package rpt

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// civilGroups splits a published PF group such as A1A2 or C2E into its parts.
var civilGroups = regexp.MustCompile(`A1|A2|B|C1|C2|E`)

// matchesGroup compares a published group with a filter. A single PF group also matches the
// combined values that contain it, because those posts are open to it.
func matchesGroup(kind, published, want string) bool {
	if strings.EqualFold(published, want) {
		return true
	}
	return kind == KindPF && slices.ContainsFunc(civilGroups.FindAllString(published, -1), func(part string) bool { return strings.EqualFold(part, want) })
}

// folder caches folded texts. The sheets repeat a few thousand texts in 266,000 rows.
type folder map[string]string

func (f folder) fold(s string) string {
	if v, ok := f[s]; ok {
		return v
	}
	v := foldText(s)
	if len(f) < 40_000 {
		f[s] = v
	}
	return v
}

// matcher applies the filters of a search to one row.
type matcher struct {
	SearchQuery
	province string
	terms    []queryTerm
	folded   folder
}

func newMatcher(q SearchQuery) *matcher {
	m := &matcher{SearchQuery: q, terms: splitQuery(foldText(q.Query)), folded: folder{}}
	if q.Province != "" {
		p, _ := findProvince(q.Province)
		m.province = p.code
	}
	return m
}

func (m *matcher) match(r *row) bool {
	if m.Status != "" && r.text(colStatus) != m.Status ||
		m.province != "" && r.text(colProvince) != m.province ||
		m.Group != "" && !matchesGroup(r.kind, r.text(colGroup), m.Group) {
		return false
	}
	if m.Level != 0 {
		if n, ok := parseLevel(r.cell(colLevel)); !ok || n != m.Level {
			return false
		}
	}
	for _, t := range m.terms {
		if !m.matchTerm(r, t) {
			return false
		}
	}
	return true
}

func (m *matcher) matchTerm(r *row, t queryTerm) bool {
	typed := true
	for _, w := range t.words {
		typed = typed && m.anyText(r, func(folded string) bool { return matchesWords([]string{w}, folded) })
	}
	return typed || t.place != nil && r.text(colProvince) == t.place.province && m.anyText(r, func(folded string) bool {
		return slices.ContainsFunc(t.place.names, func(name string) bool { return containsPhrase(folded, name) })
	})
}

// anyText reports whether one of the searched columns satisfies ok.
func (m *matcher) anyText(r *row, ok func(folded string) bool) bool {
	for _, id := range []columnID{colTitle, colShortTitle, colUnitName, colCentreName, colLocalityName} {
		if c := r.cell(id); c.text != "" && ok(m.folded.fold(c.text)) {
			return true
		}
	}
	return false
}

func unreadableWarning(n int) []Warning {
	if n == 0 {
		return nil
	}
	return []Warning{{"unreadable_numbers", fmt.Sprintf("%d published levels or supplements are not valid numbers and are null.", n)}}
}

// Search returns the first posts that match, and counts all of them.
func (c *Client) Search(ctx context.Context, q SearchQuery) (*SearchResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	kind := q.Kind
	var extra []Warning
	if q.Level != 0 && kind != KindPF {
		kind = KindPF
		extra = append(extra, Warning{"level_only_for_pf", "Only civil servant posts have a level, so labour posts were not searched."})
	}
	res := &SearchResult{Posts: []Post{}}
	m := newMatcher(q)
	extra = append(extra, placeWarnings(q, m.terms)...)
	var budget textBudget
	unreadable := 0
	warnings, sources, err := c.eachPost(ctx, kind, q.Ministry, nil, func(r *row) error {
		if !m.match(r) {
			return nil
		}
		status := r.text(colStatus)
		res.Matched.add(status)
		res.ByKind.of(r.kind).add(status)
		if len(res.Posts) >= q.Limit {
			return nil
		}
		p, err := r.post(&budget, &unreadable)
		res.Posts = append(res.Posts, p)
		return err
	})
	if err != nil {
		return nil, err
	}
	res.ByKind.markRead(sources, kind)
	res.Returned = len(res.Posts)
	res.Truncated = res.Matched.Posts > res.Returned
	res.Warnings = append(append(warnings, extra...), unreadableWarning(unreadable)...)
	res.Sources = sources
	return res, nil
}

// markRead turns the counts of kinds that were read without a match into zeros.
func (k *KindCounts) markRead(sources []Source, kind string) {
	for _, want := range kindsOf(kind) {
		if slices.ContainsFunc(sources, func(s Source) bool { return strings.HasSuffix(s.URL, strings.ToUpper(want)+".xlsx") }) {
			k.of(want)
		}
	}
}

// Post returns the post with a code. Six live codes exist in both national workbooks, so
// the result can have one post of each kind.
func (c *Client) Post(ctx context.Context, q PostQuery) (*PostResult, error) {
	q.Code = strings.TrimSpace(q.Code)
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	res := &PostResult{Posts: []Post{}}
	var budget textBudget
	unreadable := 0
	found := func(kind string) bool {
		return slices.ContainsFunc(res.Posts, func(p Post) bool { return p.Kind == kind })
	}
	warnings, sources, err := c.eachPost(ctx, q.Kind, q.Ministry, found, func(r *row) error {
		if r.text(colPost) != q.Code {
			return nil
		}
		p, err := r.post(&budget, &unreadable)
		if err != nil {
			return err
		}
		res.Posts = append(res.Posts, p)
		return errStop
	})
	if err != nil {
		return nil, err
	}
	if len(res.Posts) == 0 {
		msg := "no post has the code " + q.Code + " in the current job catalogue"
		if q.Ministry != "" || q.Kind != "" && q.Kind != KindAll {
			msg += " with these filters"
		}
		return nil, &NotFoundError{Message: msg}
	}
	if len(res.Posts) > 1 {
		warnings = append(warnings, Warning{"code_in_both_kinds", "This code belongs to two unrelated posts, one civil servant and one labour post."})
	}
	res.Warnings, res.Sources = append(warnings, unreadableWarning(unreadable)...), sources
	return res, nil
}

// tally counts posts by the values of one column.
type tally struct {
	groups map[string]*Group
	budget *textBudget
}

func newTally(b *textBudget) *tally { return &tally{groups: map[string]*Group{}, budget: b} }

// add counts one row. name is only copied for a new key.
func (t *tally) add(kind string, key, name cell, status string) error {
	id := kind + "|" + strings.TrimSpace(key.text)
	g, ok := t.groups[id]
	if !ok {
		if len(t.groups) >= maxGroups {
			return formatErrorf("a breakdown has too many values")
		}
		k, err := t.budget.text(key, maxFieldBytes)
		if err != nil {
			return err
		}
		n, err := t.budget.text(name, maxFieldBytes)
		if err != nil {
			return err
		}
		g = &Group{Key: k, Name: n, Kind: kind}
		t.groups[id] = g
	}
	g.add(status)
	return nil
}

func (t *tally) addMinistry(r *row, status string) error {
	return t.add("", r.cell(colMinistry), r.cell(colMinistryName), status)
}

func (t *tally) addProvince(r *row, status string) error {
	name := r.cell(colProvinceName)
	if p, ok := provinceByCode(r.text(colProvince)); ok {
		name = cell{cellText, p.name}
	}
	return t.add("", r.cell(colProvince), name, status)
}

// sorted returns the groups with the most posts first.
func (t *tally) sorted() []Group {
	out := make([]Group, 0, len(t.groups))
	for _, g := range t.groups {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Posts, a.Posts), cmp.Compare(a.Kind, b.Kind), cmp.Compare(valueOr(a.Key, ""), valueOr(b.Key, "")))
	})
	return out
}

// Vacancies counts posts by published status, in total, by ministry, and by province.
func (c *Client) Vacancies(ctx context.Context, q VacancyQuery) (*VacancyResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	m := newMatcher(SearchQuery{Province: q.Province})
	res := &VacancyResult{}
	var budget textBudget
	ministries, places := newTally(&budget), newTally(&budget)
	warnings, sources, err := c.eachPost(ctx, q.Kind, q.Ministry, nil, func(r *row) error {
		if !m.match(r) {
			return nil
		}
		status := r.text(colStatus)
		res.Total.add(status)
		res.ByKind.of(r.kind).add(status)
		if err := ministries.addMinistry(r, status); err != nil {
			return err
		}
		return places.addProvince(r, status)
	})
	if err != nil {
		return nil, err
	}
	res.ByKind.markRead(sources, q.Kind)
	res.ByMinistry, res.ByProvince = ministries.sorted(), places.sorted()
	res.Warnings, res.Sources = warnings, sources
	return res, nil
}

// Stats counts all posts by one dimension.
func (c *Client) Stats(ctx context.Context, by, kind string) (*StatsResult, error) {
	if err := validateStats(by, kind); err != nil {
		return nil, err
	}
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	var extra []Warning
	if by == "level" && kind != KindPF {
		kind = KindPF
		extra = append(extra, Warning{"level_only_for_pf", "Only civil servant posts have a level, so labour posts are not counted."})
	}
	if by == "group" && kind != KindPF && kind != KindPL {
		extra = append(extra, Warning{"groups_not_comparable", "Civil servant groups (pf) and professional groups (pl) are different classifications, even when their codes look alike. See kind."})
	}
	res := &StatsResult{By: by}
	var budget textBudget
	groups := newTally(&budget)
	warnings, sources, err := c.eachPost(ctx, kind, "", nil, func(r *row) error {
		status := r.text(colStatus)
		res.Total.add(status)
		res.ByKind.of(r.kind).add(status)
		switch by {
		case "ministry":
			return groups.addMinistry(r, status)
		case "province":
			return groups.addProvince(r, status)
		case "level":
			return groups.add("", r.cell(colLevel), cell{}, status)
		}
		return groups.add(r.kind, r.cell(colGroup), cell{}, status)
	})
	if err != nil {
		return nil, err
	}
	res.Groups = groups.sorted()
	if by == "level" {
		level := func(g Group) int { n, _ := strconv.Atoi(valueOr(g.Key, "")); return n }
		slices.SortStableFunc(res.Groups, func(a, b Group) int { return cmp.Compare(level(b), level(a)) })
	}
	res.Warnings, res.Sources = append(warnings, extra...), sources
	return res, nil
}

// Info lists what the portal links now. It downloads no workbook.
func (c *Client) Info(ctx context.Context) (*InfoResult, error) {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	p, cached, err := c.page(ctx, LandingPath, "the RPT page")
	if err != nil {
		return nil, err
	}
	links := pageLinks(p.body)
	editions, warnings, err := c.nationalEditions(ctx, kindsOf(KindAll))
	if err != nil {
		return nil, err
	}
	res := &InfoResult{
		Workbooks:  []WorkbookLink{},
		Ministries: []MinistryPage{},
		Warnings:   append([]Warning{statusWarning()}, warnings...),
		Sources:    []Source{c.source("Relaciones de Puestos de Trabajo, portal page", LandingPath, p, cached)},
	}
	if m := updateNotice.Find(p.body); m != nil {
		s := strings.Join(strings.Fields(string(m)), " ")
		res.UpdateNotice = &s
	}
	for _, e := range editions {
		res.Workbooks = append(res.Workbooks, WorkbookLink{Kind: e.kind, URL: c.baseURL + e.path, LinkDate: e.date})
	}
	for _, l := range ministryPages(links) {
		if len(l.text) > maxFieldBytes || len(res.Ministries) >= 200 {
			return nil, readError(ctx, formatErrorf("the list of ministries is not plausible"), "the RPT page")
		}
		res.Ministries = append(res.Ministries, MinistryPage{Acronym: strings.ToUpper(pageAcronym(l.path)), Name: l.text, URL: c.baseURL + l.path})
	}
	return res, nil
}
