package cli

import "github.com/AbrahamCete/transparencia-cli/internal/portal"

const usageText = `transparencia - Spain's central government transparency portal: CLI and read-only stdio MCP server

Usage:
  transparencia <command> [flags]
  transparencia rpt <subcommand> [flags]

Commands:
  categories            Supported categories with their current number of records
  ministries            Names and DIR3 codes for --ministry
  salaries              Gross annual pay of senior posts (altos cargos)
  agreements            Agreements (convenios) and management assignments (encomiendas)
  revolving-door        Authorisations for private activities after leaving office
  severance             Compensation of former senior officials after leaving office
  rpt <subcommand>      Job catalogue (RPT) of the Central Administration: search, post, vacancies,
                        stats, keys, info (see 'transparencia help rpt')
  mcp                   Run the read-only JSON-RPC 2.0 MCP server over stdio
  version               Print the CLI version
  help [command]        Show general or per-command help, such as 'help rpt search'

Common flags (rpt has its own; see 'transparencia help rpt'):
  --ministry <name>     Department by name or DIR3 code (see 'transparencia ministries')
  --query <words>       Whole words that a row must contain; case and accents are ignored
  --limit <n>           Rows per page, 1..500 (default 50)
  --offset <n>          Matching rows to skip (default 0)
  --human               Terminal-safe text with a Source footer (default: JSON)
  --timeout <dur>       Deadline for the whole command (default: 90s)

Completeness:
  One export of the portal holds at most 2,000 rows, and the portal cuts longer ones without
  notice. Every result has the true portal_total, the exported_rows, and truncated. If
  truncated is true, narrow the search and do not treat the rows as the complete set.

Purpose:
  The portal publishes these records for the public scrutiny of public office. The tool
  deliberately has no command that combines categories by person.

Status V is not a job offer:
  In the job catalogue, a post marked V (vacante) may already be committed. Every result of
  'transparencia rpt' has the full official notice.

Environment:
  TRANSPARENCIA_BASE_URL  Loopback-only override for testing (http://localhost:<port>,
                          127.0.0.1, or [::1]); blank or other values fail with exit code 2.

Source:
  ` + portal.AttributionText + `
  ` + portal.LegalNoticeURL + `

Exit codes:
  0  Success, including a search without results and a truncated result
  1  Upstream, network, rate-limit (403/429), malformed response, or output error
  2  Invalid arguments, an ambiguous ministry, or invalid TRANSPARENCIA_BASE_URL
  3  No such ministry, post, or key
`

const commonHelp = "  --human              Text output instead of JSON\n" +
	"  --timeout <dur>      Deadline for the whole command (default 90s)\n"

const searchHelp = "  --ministry <name>    Current department by name (Igualdad) or DIR3 code (E05071601),\n" +
	"                       with its predecessors. An ambiguous name returns the candidates.\n" +
	"  --query <words>      Whole words that a row must contain in any column; case and\n" +
	"                       accents are ignored\n" +
	"  --limit <n>          Rows per page, 1..500 (default 50)\n" +
	"  --offset <n>         Matching rows to skip (default 0)\n" + commonHelp

const capHelp = "\nOne export holds at most 2,000 rows. Check truncated and portal_total in the result.\n"

var commandHelp = map[string]string{
	"categories": "Usage: transparencia categories [--human]\n" +
		"The supported categories with their current number of records, and those that are left out\n" +
		"on purpose.\n\n" + commonHelp,
	"ministries": "Usage: transparencia ministries [--human]\n" +
		"The departments of the portal's own filter, with their DIR3 codes and those of their\n" +
		"predecessors.\n\n" + commonHelp,
	"salaries": "Usage: transparencia salaries [--ministry <name>] [--year <yyyy>] [--query <words>]\n" +
		"Gross annual pay of senior posts in euros. The portal publishes posts, not names. The text of\n" +
		"a post says if the amount covers only part of a year.\n\n" +
		"  --year <yyyy>        Year of the pay, 2013 or later\n" + searchHelp + capHelp +
		"Without --ministry, --year, or --query the result is always truncated. The foreign ministry\n" +
		"alone has more rows than one export, so add --year or --query to it. If the other filters\n" +
		"select more than 2,000 rows, --query reads one export per year. That is complete, but it takes\n" +
		"about 30 requests; use a longer --timeout if the portal is slow.\n",
	"agreements": "Usage: transparencia agreements [--ministry <name>] [--active] [--query <words>]\n" +
		"Agreements and management assignments of the central government.\n\n" +
		"  --active             Only active agreements; --active=false for the others (default: both)\n" + searchHelp + capHelp +
		"If the filters select more rows, the portal's own search preselects them by one word of\n" +
		"--query (portal_search_term), and base_portal_total has their number before that. That\n" +
		"search distinguishes accents in some words, so write them (\"camión\"): it is then asked for\n" +
		"both spellings. Accents of common place names (leon, jaen) are added for you. Rows that\n" +
		"the portal's search does not find are left out. If it finds none of the words, the result is\n" +
		"truncated instead of empty: narrow it by --ministry and --active.\n",
	"revolving-door": "Usage: transparencia revolving-door [--ministry <name>] [--company <words>] [--query <words>]\n" +
		"Authorisations that former senior officials received for private activities.\n\n" +
		"  --company <words>    Whole words in the company or activity\n" + searchHelp + capHelp,
	"severance": "Usage: transparencia severance [--ministry <name>] [--query <words>]\n" +
		"Compensation in euros that former senior officials received after leaving office.\n\n" + searchHelp + capHelp,
	"mcp":     "Usage: transparencia mcp\nRun the read-only JSON-RPC 2.0 MCP server over stdin/stdout (one JSON message per line).\n",
	"version": "Usage: transparencia version [--human]\nPrint the CLI version.\n",
	"help":    "Usage: transparencia help [command]\nShow general help or the help of one command, such as 'help salaries' or 'help rpt search'.\n",
	"rpt":     rptHelp,
	"rpt search": "Usage: transparencia rpt search [flags]\n" +
		"Posts that match every filter, in workbook order, and how many match in total.\n" + rptStatusHelp +
		rptKindHelp + rptMinistryHelp + rptProvinceHelp +
		"  --level <n>            Civil servant level (nivel), 1..30; labour posts have none\n" +
		"  --group <g>            Published group: A1, C1C2, M1, ... A single civil servant group\n" +
		"                         also matches combined values: A2 matches A1A2 and A2C1\n" +
		"  --status <s>           V (marked vacant) or NV (not vacant)\n" +
		"  --query <text>         Words of the title, unit, directive centre, or locality. Use\n" +
		"                         --province for places: many posts do not name theirs. Gerona\n" +
		"                         and Girona, and similar pairs of names, are equivalent.\n" +
		"  --limit <n>            Posts to return, 1..500 (default 20)\n" + rptCommonHelp,
	"rpt post": "Usage: transparencia rpt post <code> [flags]\n" +
		"One post with all its published fields. A few codes exist as a civil servant post and as\n" +
		"an unrelated labour post; both are returned.\n" + rptStatusHelp + rptKindHelp + rptMinistryHelp + rptCommonHelp,
	"rpt vacancies": "Usage: transparencia rpt vacancies [flags]\n" +
		"Number of posts marked V and NV, in total, by ministry, and by province.\n" + rptStatusHelp +
		rptKindHelp + rptMinistryHelp + rptProvinceHelp + rptCommonHelp,
	"rpt stats": "Usage: transparencia rpt stats --by <dimension> [flags]\n" +
		"Number of posts by one dimension in the national workbooks.\n\n" +
		"  --by <dimension>       ministry, province, level (civil servants only), or group\n" + rptKindHelp + rptCommonHelp,
	"rpt keys": "Usage: transparencia rpt keys [<code>] [flags]\n" +
		"Meaning of a code, such as EX11, H.E, or \"D7 1.1\", from the key sheets of the workbooks.\n" +
		"One code can have several meanings. Without a code, every key is listed.\n\n" +
		rptKindHelp + rptMinistryHelp + rptCommonHelp,
	"rpt info": "Usage: transparencia rpt info [flags]\n" +
		"Current national workbooks and ministry pages. It downloads no workbook.\n\n" + rptCommonHelp,
}

const rptHelp = `Usage: transparencia rpt <subcommand> [flags]
Job catalogue (Relaciones de Puestos de Trabajo, RPT) of Spain's Central Administration, from
the workbooks that the portal publishes every quarter.

Subcommands:
  search           Posts by ministry, province, level, group, status, or words
  post <code>      One post with all its published fields
  vacancies        Posts marked V and NV, in total, by ministry, and by province
  stats            Posts by ministry, province, level, or group (--by <dimension>)
  keys [<code>]    Meaning of the codes that the catalogue uses
  info             Workbooks and ministry pages that the portal links now

Run 'transparencia help rpt <subcommand>' for the flags of a subcommand.

Status V is not a job offer:
  The portal says that the status "no se corresponde estrictamente con situaciones
  jurídicas". A post marked V may already be committed. Every result has the full notice.

Speed:
  With --ministry, the small workbooks of that ministry are read. Without it, the national
  workbooks are: 36 MB to download and several seconds to read.

Exit codes:
  0  Success
  1  Upstream, network, rate-limit (403/429), malformed response, or output error
  2  Invalid arguments, ambiguous ministry, or invalid TRANSPARENCIA_BASE_URL
  3  Unknown post, key, or ministry
`

const rptCommonHelp = "  --human                Text output instead of JSON\n" +
	"  --timeout <dur>        Deadline for the whole command (default 90s)\n"

const rptKindHelp = "  --kind <kind>          pf (civil servants), pl (labour staff), or all (default)\n"

const rptMinistryHelp = "  --ministry <m>         Ministry or body: code (50244), acronym (MAPA, AEAT), or a\n" +
	"                         distinctive part of the name. Agencies are separate bodies.\n"

const rptProvinceHelp = "  --province <p>         Province of the unit: name, two-digit code, or Extranjero\n"

const rptStatusHelp = "Status V is not a job offer: the post may already be committed.\n\n"
