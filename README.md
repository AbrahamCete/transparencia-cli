# transparencia-cli

Command line tool and read-only MCP server for the
[Portal de la Transparencia](https://transparencia.gob.es/), the transparency portal of
Spain's central government. It reads the portal's own search exports in four categories:

| Command | Portal category | Records in December 2026 |
| --- | --- | --- |
| `salaries` | Gross annual pay of senior posts (*retribuciones de altos cargos*) | 9,185 |
| `agreements` | Agreements and management assignments (*convenios y encomiendas*) | 50,057, of which 16,574 active |
| `revolving-door` | Private activities authorised after leaving office (*actividad privada*) | 644 |
| `severance` | Compensation after leaving office (*indemnizaciones tras cese*) | 93 |

It has no dependencies outside the Go standard library, needs no API key, and never
writes to disk.

## Install

```bash
CGO_ENABLED=0 go build -o transparencia ./cmd/transparencia   # Go 1.24 or later
```

Releases provide archives for Linux, macOS, and Windows (`amd64` and `arm64`) with
`checksums.txt`.

## Usage

```bash
# What there is, and the names for --ministry
transparencia categories --human
transparencia ministries --human

# Pay of senior posts
transparencia salaries --ministry "Presidencia del Gobierno" --human
transparencia salaries --year 2025 --query "secretaria estado"

# Agreements
transparencia agreements --ministry Igualdad --active
transparencia agreements --active --query "universidad málaga"

# After leaving office
transparencia revolving-door --company telefonica
transparencia severance --human
```

Output is JSON. Add `--human` for text. Run `transparencia help <command>` for every flag.

| Flag | Meaning |
| --- | --- |
| `--ministry` | Current department by name or DIR3 code, with its predecessors. An ambiguous name such as `presidencia` returns the candidates. |
| `--query` | Whole words that must all occur in the published columns. Case and accents are ignored. |
| `--year` | Year of the pay (`salaries` only) |
| `--active` | Only active agreements; `--active=false` for the others (`agreements` only) |
| `--company` | Whole words in the company or activity (`revolving-door` only) |
| `--limit`, `--offset` | Page of matching rows (default 50, maximum 500). `next_offset` gives the next page. |
| `--timeout` | Deadline for the whole command (default `90s`) |
| `--human` | Text output with a `Source:` footer |

| Exit code | Meaning |
| --- | --- |
| `0` | Success, including a search without results and a truncated result |
| `1` | Upstream, network, rate limit (`403`/`429`), malformed response, or output error |
| `2` | Invalid arguments, an ambiguous ministry, or invalid `TRANSPARENCIA_BASE_URL` |
| `3` | No such ministry |

## Is the result complete?

**One export holds at most 2,000 rows, and the portal cuts longer ones without notice.** It
answers with HTTP 200 and 2,000 rows, whatever the true number is. This tool therefore reads
the true number from the search page before every export, and each result states:

- `portal_total`: the records that the portal reports for the filters that it applies itself
  (`--ministry`, `--year`, `--active`, and `portal_search_term`);
- `base_portal_total`: the same number before the preselection by `portal_search_term`;
- `exported_rows`: the rows that the exports really had;
- `truncated`: `true` if rows are missing. The `truncated` warning then says how to narrow the
  search. Do not count, add up, or rank the rows of a truncated result.

If the export has another number of rows than announced, there is a `row_count_mismatch`
warning. If the portal ignores a filter, the command fails instead of returning other data.

To get complete results:

- `salaries`: use `--year`, `--ministry`, or `--query`. The foreign ministry has 2,672 rows, so
  it also needs `--year` or `--query`. If the other filters select more than 2,000 records, a
  search with `--query` and without `--year` reads one export per year since 2013 and joins them.
- `agreements`: use `--ministry` with `--active`. The interior ministry has 2,214 active
  agreements, so it also needs a `--query` with a word that the portal's own search finds.
- `revolving-door` and `severance` always fit in one export.

`total_matched` counts the rows after `--query` and `--company`, which the tool applies to the
exported rows. If the other filters select more than 2,000 agreements, the portal's own search
first preselects them by one word of `--query`. That word is in `portal_search_term`, and a
`portal_text_search` warning explains it: rows that the portal's search does not find are left
out. If it finds none of the words, that is not proof that no row has them. The result is then
based on the first 2,000 rows and has `truncated: true`. The other categories never use the
portal's search, because it does not cover their published columns reliably.

Rows are sorted by all columns, so the pages of a complete result fit together even if they come
from separate commands. The portal chooses the rows of a truncated export, and its choice may
vary between requests, so pages of a truncated result may skip or repeat rows.

## Read the data correctly

Every response has a `warnings` array with the caveats that apply to it.

- **The ministry filter has a gap.** It covers the current departments and their predecessors,
  but not the few records without either. In December 2026 the sum over all departments was
  9,135 of 9,185 salaries. Results with `--ministry` have a `ministry_filter_gap` warning.
- **Names of their time.** The `ministry` column keeps the name that the department had then,
  so it can differ from the filter.
- **Pay belongs to posts.** The portal publishes no names for salaries. The text of a post
  says if the amount covers only part of a year. Amounts are gross euros. According to the
  portal, posts marked `(*)` include seniority pay, and amounts leave out the allowance for
  service abroad.
- **Missing values** are `null`, never `0`. The portal publishes some broken cells, such as
  `nu` instead of an amount. They are counted in an `unreadable_cells` warning. A severance
  payment without an end date has `null` there.
- **Dates** are `YYYY-MM-DD`.

## Scope and purpose

The portal publishes these records so that citizens can scrutinise public office (Ley 19/2013,
de transparencia). Some of them name former senior officials. This tool deliberately has no
command that combines categories by person. Please do not use it to build profiles of
individuals. Personal data remains subject to data protection law.

Left out on purpose:

- `contratos` and `subvenciones`: contracts and grants have dedicated sources and tools.
- `eeppcompatibilidades_ind` and `bienesinmuebles_ind`: they have more than 2,000 records, and
  no filter is known to split them completely, so no complete result could be promised.

## MCP server

`transparencia mcp` serves newline-delimited JSON-RPC 2.0 over stdio.

```json
{ "mcpServers": { "transparencia": { "command": "transparencia", "args": ["mcp"] } } }
```

| Tool | Command | Arguments besides `ministry`, `query`, `limit`, and `offset` |
| --- | --- | --- |
| `transparencia_salaries` | `salaries` | `year` |
| `transparencia_agreements` | `agreements` | `active` |
| `transparencia_revolving_door` | `revolving-door` | `company` |
| `transparencia_severance` | `severance` | |

All tools are read-only. Frames are limited to 2 MiB in both directions. Input also has to fit
in a 1 MiB queue, so the largest request that the server accepts is slightly under 1 MiB.

## Network behaviour

- Only `GET` requests to one origin over HTTP/1.1, with an honest `User-Agent` and no cookies.
  Redirects must keep the same origin, path, and query.
- A command makes two requests: a search page of about 0.6 MB and an export of up to 0.13 MB.
  `--ministry` adds one page, and the search in many agreements adds up to four. `salaries` with
  `--query` in a large set makes two requests per year, about 30 in total and three at a time.
  It usually takes 15 to 40 seconds.
- One retry, only after HTTP `503`, and only if `Retry-After` is absent or at most five
  seconds. Nothing else is retried.
- Results stay in memory for 30 minutes (at most 64 entries and 32 MiB). `cached` in `sources`
  shows when no request was made. An export with an unexpected number of rows is not kept.
- An export is a ZIP file that contains an XLSX file, which is a ZIP file too. Both layers have
  limits. Outer file: 4 MiB, 8 entries, and 8 MiB unpacked. Workbook: 64 entries, 16 MiB per
  sheet, 8 MiB of shared strings, 10,000 rows, 8 KiB per cell, 64 KiB and 128 attributes per
  XML element, and 8 MiB of cell text.
- `TRANSPARENCIA_BASE_URL` replaces the origin for tests. It accepts only loopback addresses;
  blank or other values stop the program with exit code `2`.

## Development

```bash
gofmt -l .
go vet ./...
go test -race -cover -count=1 ./...
TRANSPARENCIA_LIVE=1 go test -v -count=1 -run TestLive ./...   # about 100 requests
```

## Licences

The code is under the [MIT licence](LICENSE).

**Origen de los datos: Portal de la Transparencia de la Administración General del Estado.**
The [reuse conditions](https://transparencia.gob.es/utilidades/aviso-legal/reutilizacion)
allow commercial and non-commercial reuse, including transformation, if the source is cited and
the meaning of the data is not distorted. The portal does not take part in this project,
sponsor it, or endorse it. See also the [notice in Spanish](docs/reforma-digital-README.md).
