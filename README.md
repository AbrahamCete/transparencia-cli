# transparencia-cli

Command line tool and read-only MCP server for the
[Portal de la Transparencia](https://transparencia.gob.es/), the transparency portal of
Spain's central government. It covers two parts of the portal:

- **Active publicity**: the portal's own search exports in four categories.
- **Job catalogue** (*Relaciones de Puestos de Trabajo*, RPT): the workbooks that the portal
  [publishes every quarter](https://transparencia.gob.es/publicidad-activa/por-materias/organizacion-empleo/relaciones-puestos-trabajo),
  with 266,041 posts on 1 October 2026: 217,540 for civil servants (PF) and 48,501 for labour
  staff (PL).

| Command | Portal category | Records in December 2026 |
| --- | --- | --- |
| `salaries` | Gross annual pay of senior posts (*retribuciones de altos cargos*) | 9,185 |
| `agreements` | Agreements and management assignments (*convenios y encomiendas*) | 50,057, of which 16,574 active |
| `revolving-door` | Private activities authorised after leaving office (*actividad privada*) | 644 |
| `severance` | Compensation after leaving office (*indemnizaciones tras cese*) | 93 |
| `rpt <subcommand>` | Job catalogue (*relaciones de puestos de trabajo*) | 266,041 posts |

> **One export holds at most 2,000 rows.** Check `truncated` before you count or add up rows of
> the first four commands. See [Is the result complete?](#is-the-result-complete)
>
> **A post marked `V` is not a job offer.** The portal says that the status "no se corresponde
> estrictamente con situaciones jurídicas", and that a vacant post may already be committed.
> Every `rpt` response carries the
> [full official notice](https://transparencia.gob.es/publicidad-activa/por-materias/organizacion-empleo/relaciones-puestos-trabajo/mas-info-rpt).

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

# Job catalogue
transparencia rpt search --ministry MAPA --status V --group A1 --limit 10
transparencia rpt search --ministry AEAT --province Barcelona --query inspector
transparencia rpt post 5448674
transparencia rpt vacancies --ministry cultura --human
transparencia rpt stats --by level
transparencia rpt keys EX11
transparencia rpt info
```

Output is JSON. Add `--human` for text. Run `transparencia help <command>` or
`transparencia help rpt <subcommand>` for every flag. The flags of the active publicity commands
are:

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

The `rpt` subcommands also have `--timeout` and `--human`, and these flags of their own:

| Subcommand | Result | Flags |
| --- | --- | --- |
| `rpt search` | Posts that match every filter | `--kind`, `--ministry`, `--province`, `--level`, `--group`, `--status`, `--query`, `--limit` (default 20, maximum 500) |
| `rpt post <code>` | One post with all its published fields | `--kind`, `--ministry` |
| `rpt vacancies` | Posts marked `V` and `NV`: in total, by ministry, and by province | `--kind`, `--ministry`, `--province` |
| `rpt stats --by <dimension>` | Posts by `ministry`, `province`, `level`, or `group` | `--by`, `--kind` |
| `rpt keys [<code>]` | Meaning of the codes, from the key sheets of the workbooks | `--kind`, `--ministry` |
| `rpt info` | Workbooks and ministry pages that the portal links now | |

| Exit code | Meaning |
| --- | --- |
| `0` | Success, including a search without results and a truncated result |
| `1` | Upstream, network, rate limit (`403`/`429`), malformed response, or output error |
| `2` | Invalid arguments, an ambiguous ministry, or invalid `TRANSPARENCIA_BASE_URL` |
| `3` | No such ministry, post, or key |

### `rpt`: use `--ministry` when you can

With `--ministry`, only the workbooks of that ministry are read, usually in less than a second.
Without it, the national workbooks are: 36 MB to download, 374 MB of XML to read, about 8
seconds in total when this was written.

Here `--ministry` accepts a code (`50244`), an acronym (`MAPA`, `AEAT`, `CSIC`), or a distinctive
part of a name (`agricultura`), but no DIR3 codes. It selects one value of the source's ministry
column, where agencies are separate bodies: `hacienda` does not include the tax agency, and a
warning says so.

## Is the result complete?

This section is about the active publicity commands. The `rpt` commands read whole workbooks, so
their counts cover every published post. If `rpt search` returns fewer posts than match, it has
`truncated: true`, and `matched` still counts all of them.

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
  Exports of more than 1,000 agreements have an `unstable_export` warning: the portal builds them
  in several steps without a stable order, so they can repeat a few rows in place of others.
- `revolving-door` and `severance` always fit in one export.

`total_matched` counts the rows after `--query` and `--company`, which the tool applies to the
exported rows. If the other filters select more than 2,000 agreements, the portal's own search
first preselects them by one word of `--query`. That search distinguishes accents in some words:
in December 2026 it found 79 agreements for `leon` and 1,039 for `león`. The tool therefore asks
for both spellings at once (`león leon`), and the portal returns each record once. It adds the
accents of common Spanish place names itself, but it cannot guess those of other words, so write
them. The word is in `portal_search_term` with its spellings, and a
`portal_text_search` warning explains it: rows that the portal's search does not find are left
out. If it finds none of the words, that is not proof that no row has them. The result is then
based on the first 2,000 rows and has `truncated: true`. The other categories never use the
portal's search, because it does not cover their published columns reliably.

Rows are sorted by all columns, so the pages of a complete result fit together even if they come
from separate commands. The portal chooses the rows of a truncated export, and its choice may
vary between requests, so pages of a truncated result may skip or repeat rows.

## Read the data correctly

Every response has a `warnings` array with the caveats that apply to it.

### Active publicity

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

### Job catalogue

- **Two kinds of posts.** Civil servant posts have a `civil_servant` object (level, specific
  supplement, group). Labour posts have a `labour` object (professional group, specialty). A
  field that the source leaves empty is `null`, never `0`.
- **Post codes are unique within a kind, not across kinds.** In October 2026 six codes named a
  civil servant post and an unrelated labour post. `post` returns both.
- **`--group A2` also finds `A1A2` and `A2C1`**, because those posts are open to group A2.
  `--group A2C1` finds only that value.
- **`--province` is the province of the unit.** `residence_requirement` is a separate published
  requirement, and it can name another province.
- **`--query` finds places by name only.** The workbooks mostly use official names (`GIRONA`,
  `LLEIDA`, `CORUÑA, A`). The Castilian and co-official names of provinces and capitals are
  equivalent for units of that province, so `--query Gerona` also finds `GIRONA`. Many posts name
  no place in the searched texts, though. A `place_name_in_query` warning therefore recommends
  `--province`, which selects every post of the province.
- **Labour supplements** mix keys and amounts in one text (`E6 471.60`) and are not parsed.
- **Keys** can have several meanings. Some are below a heading that the source repeats out of
  order; they have `section_out_of_order`.
- **Dates.** `snapshot_date` and `extraction_date` come from inside the workbook, and
  `last_modified` from the server. Statuses are not updated between quarters.
- **The tax agency's PL workbook** has no key sheet. Use
  `transparencia rpt keys` without `--ministry`.

## Scope and purpose

The portal publishes these records so that citizens can scrutinise public office (Ley 19/2013,
de transparencia). Some of the active publicity records name former senior officials. This tool deliberately has no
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

Active publicity:

| Tool | Command | Arguments besides `ministry`, `query`, `limit`, and `offset` |
| --- | --- | --- |
| `transparencia_salaries` | `salaries` | `year` |
| `transparencia_agreements` | `agreements` | `active` |
| `transparencia_revolving_door` | `revolving-door` | `company` |
| `transparencia_severance` | `severance` | |

Job catalogue:

| Tool | Command | Arguments |
| --- | --- | --- |
| `transparencia_rpt_search_posts` | `rpt search` | `kind`, `ministry`, `province`, `level`, `group`, `status`, `query`, `limit` |
| `transparencia_rpt_get_post` | `rpt post` | `code`, `kind`, `ministry` |
| `transparencia_rpt_vacancy_summary` | `rpt vacancies` | `kind`, `ministry`, `province` |
| `transparencia_rpt_explain_key` | `rpt keys <code>` | `code`, `kind`, `ministry` |

Up to 16 calls can be pending, and four run at a time. Invalid calls are answered at once.
Queries that wait for a national workbook do not delay the others.

All tools are read-only. Frames are limited to 2 MiB in both directions. Input also has to fit
in a 1 MiB queue, so the largest request that the server accepts is slightly under 1 MiB.

## Network behaviour

Both parts:

- Only `GET` requests to one origin over HTTP/1.1, with an honest `User-Agent` and no cookies.
  Redirects must keep the same origin, path, and query.
- One retry, only after HTTP `503`, and only if `Retry-After` is absent or at most five
  seconds. Nothing else is retried.
- The memory target of the garbage collector is 80 MiB for a command and 112 MiB for the MCP
  server. Set `GOMEMLIMIT` to change it.
- `TRANSPARENCIA_BASE_URL` replaces the origin for tests. It accepts only loopback addresses;
  blank or other values stop the program with exit code `2`.

Active publicity:

- A command makes two requests: a search page of about 0.6 MB and an export of up to 0.13 MB.
  `--ministry` adds one page, and the search in many agreements adds up to four. `salaries` with
  `--query` in a large set makes two requests per year, about 30 in total and three at a time.
  It usually takes 15 to 40 seconds.
- Results stay in memory for 30 minutes (at most 64 entries and 32 MiB). `cached` in `sources`
  shows when no request was made. An export with an unexpected number of rows is not kept.
- An export is a ZIP file that contains an XLSX file, which is a ZIP file too. Both layers have
  limits. Outer file: 4 MiB, 8 entries, and 8 MiB unpacked. Workbook: 64 entries, 16 MiB per
  sheet, 8 MiB of shared strings, 10,000 rows, 8 KiB per cell, 64 KiB and 128 attributes per
  XML element, and 8 MiB of cell text.

Job catalogue:

- Requests go to a fixed set of routes: the RPT page, the ministry pages, and their current
  workbooks.
- The newest workbooks are found through the links of the page. If the page is gone or links
  no national workbook, those of October 2026 are read and `fallback_workbook` says so.
- Files stay in memory for 30 minutes (at most 44 MiB) and are then revalidated.
- Sheets are read as a stream that keeps only the requested posts or counters. Only one
  national workbook is in use at a time.
- Limits: 40 MiB compressed and 384 MiB of worksheets for a national workbook, 16 MiB and 192
  MiB for the others, 512 bytes per post field, and 4 MiB of text and 5000 keys per result.

## Development

```bash
gofmt -l .
go vet ./...
go test -race -cover -count=1 ./...
# About 100 requests, and several downloads of the 36 MB of national workbooks
TRANSPARENCIA_LIVE=1 go test -v -count=1 -timeout 10m -run TestLive ./...
```

## Licences

The code is under the [MIT licence](LICENSE).

**Origen de los datos: Portal de la Transparencia de la Administración General del Estado.**
The [reuse conditions](https://transparencia.gob.es/utilidades/aviso-legal/reutilizacion)
allow commercial and non-commercial reuse, including transformation, if the source and the date of
the last update are cited and the meaning of the data is not distorted. The portal does not take part in this project,
sponsor it, or endorse it. See also the [notice in Spanish](docs/reforma-digital-README.md).
