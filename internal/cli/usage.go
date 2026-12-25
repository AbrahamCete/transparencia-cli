package cli

import "github.com/AbrahamCete/transparencia-cli/internal/portal"

const usageText = `transparencia - Spain's central government transparency portal: CLI and read-only stdio MCP server

Usage:
  transparencia <command> [flags]

Commands:
  categories            Supported categories with their current number of records
  ministries            Names and DIR3 codes for --ministry
  salaries              Gross annual pay of senior posts (altos cargos)
  agreements            Agreements (convenios) and management assignments (encomiendas)
  revolving-door        Authorisations for private activities after leaving office
  severance             Compensation of former senior officials after leaving office
  mcp                   Run the read-only JSON-RPC 2.0 MCP server over stdio
  version               Print the CLI version
  help [command]        Show general or per-command help

Common flags:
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
  3  No such ministry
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
		"--query (portal_search_term), and base_portal_total has their number before that. Rows that\n" +
		"the portal's search does not find are left out. If it finds none of the words, the result is\n" +
		"truncated instead of empty: narrow it by --ministry and --active.\n",
	"revolving-door": "Usage: transparencia revolving-door [--ministry <name>] [--company <words>] [--query <words>]\n" +
		"Authorisations that former senior officials received for private activities.\n\n" +
		"  --company <words>    Whole words in the company or activity\n" + searchHelp + capHelp,
	"severance": "Usage: transparencia severance [--ministry <name>] [--query <words>]\n" +
		"Compensation in euros that former senior officials received after leaving office.\n\n" + searchHelp + capHelp,
	"mcp":     "Usage: transparencia mcp\nRun the read-only JSON-RPC 2.0 MCP server over stdin/stdout (one JSON message per line).\n",
	"version": "Usage: transparencia version [--human]\nPrint the CLI version.\n",
	"help":    "Usage: transparencia help [command]\nShow general help or the help of one command.\n",
}
