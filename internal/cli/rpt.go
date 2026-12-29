package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

const rptSubcommands = "search, post, vacancies, stats, keys, or info"

// runRPT runs the commands of the job catalogue.
func (a *App) runRPT(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.usageError(ctx, false, "rpt requires a subcommand: "+rptSubcommands+" (run 'transparencia help rpt' for usage)")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "-h", "--help":
		if len(rest) > 0 {
			return a.usageError(ctx, EffectiveHumanFlag(rest), "unexpected argument for rpt "+cmd)
		}
		return a.writeText(ctx, false, commandHelp["rpt"])
	case "search":
		return a.runRPTSearch(ctx, rest)
	case "post":
		return a.runRPTPost(ctx, rest)
	case "vacancies":
		return a.runRPTVacancies(ctx, rest)
	case "stats":
		return a.runRPTStats(ctx, rest)
	case "keys":
		return a.runRPTKeys(ctx, rest)
	case "info":
		return a.runRPTInfo(ctx, rest)
	}
	return a.usageError(ctx, EffectiveHumanFlag(args), fmt.Sprintf("unknown rpt subcommand %s: use %s (run 'transparencia help rpt' for usage)", safe.QuoteInput(cmd), rptSubcommands))
}

// rptUsage answers a command line that was not accepted: with the help if it asked for it,
// and with the error otherwise.
func (a *App) rptUsage(ctx context.Context, c *command, err error) int {
	var help *helpRequest
	if errors.As(err, &help) {
		return a.writeText(ctx, c.human, commandHelp[help.command])
	}
	return writeError(ctx, a.Stderr, c.human, err)
}

func (a *App) runRPTSearch(ctx context.Context, args []string) int {
	q := rpt.SearchQuery{Limit: rpt.DefaultLimit}
	hasLevel := false
	c := newQuery("rpt search", args)
	c.text(&q.Kind, "kind")
	c.text(&q.Ministry, "ministry")
	c.text(&q.Province, "province")
	c.integer(&q.Level, "level")
	c.text(&q.Group, "group")
	c.text(&q.Status, "status")
	c.text(&q.Query, "query")
	c.integer(&q.Limit, "limit")
	err := c.parse(args)
	if err == nil {
		c.fs.Visit(func(f *flag.Flag) { hasLevel = hasLevel || f.Name == "level" })
		if hasLevel && q.Level == 0 { // zero means "no filter" in the query
			err = &rpt.ValidationError{Message: fmt.Sprintf("level must be between 1 and %d", rpt.MaxLevel)}
		}
	}
	if err != nil {
		return a.rptUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*rpt.SearchResult, error) { return a.RPT.Search(ctx, q) }, renderRPTSearch)
}

func (a *App) runRPTPost(ctx context.Context, args []string) int {
	var q rpt.PostQuery
	c := newQuery("rpt post", args)
	c.operand = "post code"
	c.text(&q.Kind, "kind")
	c.text(&q.Ministry, "ministry")
	if err := c.parse(args); err != nil {
		return a.rptUsage(ctx, c, err)
	}
	q.Code = c.argument
	return runQuery(ctx, a, c, func(ctx context.Context) (*rpt.PostResult, error) { return a.RPT.Post(ctx, q) }, renderRPTPost)
}

func (a *App) runRPTVacancies(ctx context.Context, args []string) int {
	var q rpt.VacancyQuery
	c := newQuery("rpt vacancies", args)
	c.text(&q.Kind, "kind")
	c.text(&q.Ministry, "ministry")
	c.text(&q.Province, "province")
	if err := c.parse(args); err != nil {
		return a.rptUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*rpt.VacancyResult, error) { return a.RPT.Vacancies(ctx, q) }, renderRPTVacancies)
}

func (a *App) runRPTStats(ctx context.Context, args []string) int {
	var by, kind string
	c := newQuery("rpt stats", args)
	c.text(&by, "by")
	c.text(&kind, "kind")
	if err := c.parse(args); err != nil {
		return a.rptUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*rpt.StatsResult, error) { return a.RPT.Stats(ctx, by, kind) }, renderRPTStats)
}

func (a *App) runRPTKeys(ctx context.Context, args []string) int {
	var q rpt.KeysQuery
	c := newQuery("rpt keys", args)
	c.operand, c.optional = "key code (in quotes if it contains spaces)", true
	c.text(&q.Kind, "kind")
	c.text(&q.Ministry, "ministry")
	if err := c.parse(args); err != nil {
		return a.rptUsage(ctx, c, err)
	}
	q.Code = c.argument
	return runQuery(ctx, a, c, func(ctx context.Context) (*rpt.KeysResult, error) { return a.RPT.Keys(ctx, q) }, renderRPTKeys)
}

func (a *App) runRPTInfo(ctx context.Context, args []string) int {
	c := newQuery("rpt info", args)
	if err := c.parse(args); err != nil {
		return a.rptUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, a.RPT.Info, renderRPTInfo)
}
