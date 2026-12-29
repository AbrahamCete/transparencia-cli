package portal

import (
	"context"
	"slices"
	"strings"
)

// directory is the unfiltered selection whose page is used for the list of ministries. Every
// search page has the same list, and this category has the shortest one.
var directory = selection{cat: catSeverance}

// Ministries lists the departments of the portal's own filter.
func (c *Client) Ministries(ctx context.Context) (*MinistriesResult, error) {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()
	page, src, err := c.lookup(ctx, directory)
	if err != nil {
		return nil, err
	}
	return &MinistriesResult{Ministries: page.Ministries, Provenance: Provenance{Warnings: []Warning{ministryGap}, Sources: []Source{src}}}, nil
}

var ministryGap = Warning{WarnMinistryGap, "The portal's ministry filter covers the current departments and their predecessors, but it leaves out the few records that belong to none of them. The sum over all ministries is therefore below the total of the category. Rows keep the department name of their time."}

// resolveMinistry finds one ministry by a DIR3 code, by its name, or by words that only one
// name has.
func resolveMinistry(list []Ministry, query string) (*Ministry, error) {
	code := strings.ToUpper(strings.TrimSpace(query))
	full := foldText(query)
	words := strings.Fields(full)
	var partial, loose []Ministry
	for _, m := range list {
		name := foldText(m.Name)
		if slices.Contains(m.Codes, code) || name == full || shortName(name) == shortName(full) {
			return &m, nil
		}
		if containsWords(words, m.Name) {
			partial = append(partial, m)
		}
		if significant := withoutLinks(words); len(significant) > 0 && containsWords(significant, m.Name) {
			loose = append(loose, m)
		}
	}
	if len(partial) == 0 {
		partial = loose
	}
	switch len(partial) {
	case 0:
		return nil, &NotFoundError{Message: "the portal's active-publicity filter has no such ministry; use a department name or DIR3 code such as E05071601 (RPT catalogue codes and acronyms do not apply here; run 'transparencia ministries' for valid values)"}
	case 1:
		return &partial[0], nil
	}
	names := make([]string, len(partial))
	for i, m := range partial {
		names[i] = m.Name
	}
	return nil, &ValidationError{Message: "ministry is ambiguous; use one of: " + strings.Join(names, "; ")}
}

// withoutLinks removes articles and similar words. The portal publishes "Ministerio para
// Transición Ecológica y Reto el Demográfico", which lacks a "la" of the official name.
func withoutLinks(words []string) []string {
	return slices.DeleteFunc(slices.Clone(words), func(w string) bool {
		return slices.Contains([]string{"de", "del", "la", "las", "el", "los", "y", "e", "para"}, w)
	})
}

// shortName removes "ministerio de" and similar prefixes from a folded name.
func shortName(folded string) string {
	rest, ok := strings.CutPrefix(folded, "ministerio ")
	if !ok {
		return folded
	}
	for _, link := range []string{"de la ", "para la ", "del ", "de ", "para "} {
		if s, ok := strings.CutPrefix(rest, link); ok {
			return s
		}
	}
	return rest
}
