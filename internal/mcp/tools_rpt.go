package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
)

func stringProp(pattern, description string) props {
	return props{"type": "string", "pattern": pattern, "description": description}
}

func enumProp(values []string, description string) props {
	return props{"type": "string", "enum": values, "description": description}
}

func integerProp(hi int, description string) props {
	return props{"type": "integer", "minimum": 1, "maximum": hi, "description": description}
}

// rptTools describes the tools of the job catalogue.
func rptTools() []toolDefinition {
	const caveats = " Status V (vacante) is NOT an open job offer: the post may already be committed, and the status does not strictly match legal situations. Always pass on the official notice in the warnings array, and cite the attribution and snapshot_date in sources."
	kind := enumProp(rpt.Kinds, "pf: civil servants; pl: labour staff; all (default).")
	ministry := textProp("Ministry or body: RPT catalogue code (50244), acronym (MAPA, AEAT, CSIC), or a distinctive part of the name (not interchangeable with active-publicity DIR3 codes). Strongly preferred: it reads small workbooks instead of 36 MB national ones. Agencies are separate bodies.")
	province := textProp("Province of the unit: name (Madrid, A Coruña), two-digit code (28), or Extranjero for posts abroad.")
	return []toolDefinition{
		{
			Name:        "transparencia_rpt_search_posts",
			Description: "Search the job catalogue (Relaciones de Puestos de Trabajo) of Spain's Central Administration: 266,000 civil servant and labour posts with unit, location, level, specific supplement, group, and status. All filters must match. matched counts every match; posts has the first ones." + caveats,
			InputSchema: objectSchema([]string{}, props{
				"kind": kind, "ministry": ministry, "province": province,
				"level":  integerProp(rpt.MaxLevel, "Civil servant level (nivel de complemento de destino). Labour posts have none."),
				"group":  stringProp(rpt.GroupPattern, "Published group, such as A1, C1C2, or M1. A single civil servant group also matches combined values: A2 matches A1A2."),
				"status": enumProp(rpt.Statuses, "V: marked vacant (not a job offer); NV: not vacant."),
				"query":  textProp("Words of the title, unit, directive centre, or locality, in Spanish. Accents are ignored. Use province instead for places: many posts do not name theirs."),
				"limit":  integerProp(rpt.MaxLimit, fmt.Sprintf("Posts to return (default %d).", rpt.DefaultLimit)),
			}),
			Annotations: readOnly,
		},
		{
			Name:        "transparencia_rpt_get_post",
			Description: "One post of the job catalogue with all its published fields. A few codes exist as a civil servant post and as an unrelated labour post; both are returned. Use transparencia_rpt_explain_key for the codes in its fields." + caveats,
			InputSchema: objectSchema([]string{"code"}, props{
				"code": stringProp(rpt.PostCodePattern, "Numeric post code, such as 5448674."),
				"kind": kind, "ministry": ministry,
			}),
			Annotations: readOnly,
		},
		{
			Name:        "transparencia_rpt_vacancy_summary",
			Description: "Number of posts marked V (vacante) and NV (no vacante), in total, by kind, by ministry, and by province." + caveats,
			InputSchema: objectSchema([]string{}, props{"kind": kind, "ministry": ministry, "province": province}),
			Annotations: readOnly,
		},
		{
			Name:        "transparencia_rpt_explain_key",
			Description: "Official meaning of a code that the job catalogue uses, such as EX11, H.E, AE, or M1. One code can have several meanings: choose by kind and section. Explain combined values such as \"D.H, FC4\" one code at a time.",
			InputSchema: objectSchema([]string{"code"}, props{
				"code":     textProp("The code as published, such as EX11. Upper and lower case are equal."),
				"kind":     kind,
				"ministry": textProp("Read the key sheet of this ministry or body, which is faster but only has the codes that it uses. Same values as in transparencia_rpt_search_posts."),
			}),
			Annotations: readOnly,
		},
	}
}

func prepareRPTSearch(raw json.RawMessage) (toolRun, error) {
	q := rpt.SearchQuery{Limit: rpt.DefaultLimit}
	if err := decodeArgs(raw, arguments{
		"kind": &q.Kind, "ministry": &q.Ministry, "province": &q.Province, "level": &q.Level,
		"group": &q.Group, "status": &q.Status, "query": &q.Query, "limit": &q.Limit,
	}); err != nil {
		return nil, err
	}
	return func(ctx context.Context, c Clients) (any, error) { return c.RPT.Search(ctx, q) }, q.Validate()
}

func prepareRPTPost(raw json.RawMessage) (toolRun, error) {
	var q rpt.PostQuery
	if err := decodeArgs(raw, arguments{"code": &q.Code, "kind": &q.Kind, "ministry": &q.Ministry}); err != nil {
		return nil, err
	}
	q.Code = strings.TrimSpace(q.Code)
	return func(ctx context.Context, c Clients) (any, error) { return c.RPT.Post(ctx, q) }, q.Validate()
}

func prepareRPTVacancies(raw json.RawMessage) (toolRun, error) {
	var q rpt.VacancyQuery
	if err := decodeArgs(raw, arguments{"kind": &q.Kind, "ministry": &q.Ministry, "province": &q.Province}); err != nil {
		return nil, err
	}
	return func(ctx context.Context, c Clients) (any, error) { return c.RPT.Vacancies(ctx, q) }, q.Validate()
}

func prepareRPTKeys(raw json.RawMessage) (toolRun, error) {
	var q rpt.KeysQuery
	if err := decodeArgs(raw, arguments{"code": &q.Code, "kind": &q.Kind, "ministry": &q.Ministry}); err != nil {
		return nil, err
	}
	if q.Code == "" {
		return nil, &rpt.ValidationError{Message: `argument "code" is required`}
	}
	return func(ctx context.Context, c Clients) (any, error) { return c.RPT.Keys(ctx, q) }, q.Validate()
}
