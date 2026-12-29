// Package cli implements the transparencia command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/portal"
	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

// App encapsulates CLI dependencies for testable execution.
type App struct {
	Version string
	Portal  *portal.Client // active publicity
	RPT     *rpt.Client    // job catalogue
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	RunMCP  func(ctx context.Context, portalClient *portal.Client, rptClient *rpt.Client, in io.Reader, out io.Writer) error
}

// Run executes the CLI command and returns a stable exit code (0/1/2/3).
func (a *App) Run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.writeText(ctx, false, usageText)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "-h", "--help":
		if len(rest) > 0 {
			return a.usageError(ctx, EffectiveHumanFlag(rest), "unexpected argument for "+cmd)
		}
		return a.writeText(ctx, false, usageText)
	case "help":
		return a.runHelp(ctx, rest)
	case "version", "--version":
		return a.runVersion(ctx, rest)
	case "mcp":
		return a.runMCP(ctx, rest)
	case "categories":
		return a.runCategories(ctx, rest)
	case "ministries":
		return a.runMinistries(ctx, rest)
	case "salaries":
		return a.runSalaries(ctx, rest)
	case "agreements":
		return a.runAgreements(ctx, rest)
	case "revolving-door":
		return a.runRevolvingDoor(ctx, rest)
	case "severance":
		return a.runSeverance(ctx, rest)
	case "rpt":
		return a.runRPT(ctx, rest)
	}
	return a.usageError(ctx, EffectiveHumanFlag(args), fmt.Sprintf("unknown command %s (run 'transparencia help' for usage)", safe.QuoteInput(cmd)))
}

func (a *App) usageError(ctx context.Context, human bool, msg string) int {
	return writeError(ctx, a.Stderr, human, &portal.ValidationError{Message: msg})
}

func (a *App) writeText(ctx context.Context, human bool, text string) int {
	if err := writeBytesContext(ctx, a.Stdout, []byte(text)); err != nil {
		return writeError(ctx, a.Stderr, human, err)
	}
	return ExitOK
}

func (a *App) commandUsage(ctx context.Context, c *command, err error) int {
	var help *helpRequest
	if errors.As(err, &help) {
		return a.writeText(ctx, c.human, commandHelp[help.command])
	}
	return writeError(ctx, a.Stderr, c.human, err)
}

func (a *App) runHelp(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		return a.writeText(ctx, false, commandHelp["help"])
	}
	if len(args) == 2 && args[0] == "rpt" {
		topic := strings.Join(args, " ")
		if text, ok := commandHelp[topic]; ok {
			return a.writeText(ctx, false, text)
		}
		return a.usageError(ctx, EffectiveHumanFlag(args), fmt.Sprintf("unknown help topic %s: use %s", safe.QuoteInput(topic), rptSubcommands))
	}
	switch {
	case len(args) == 0:
		return a.writeText(ctx, false, usageText)
	case len(args) > 1:
		return a.usageError(ctx, EffectiveHumanFlag(args), "help accepts at most one command name")
	}
	text, ok := commandHelp[args[0]]
	if !ok {
		return a.usageError(ctx, EffectiveHumanFlag(args), "unknown help topic "+safe.QuoteInput(args[0]))
	}
	return a.writeText(ctx, false, text)
}

func (a *App) runVersion(ctx context.Context, args []string) int {
	c := newCommand("version", args)
	if err := c.parse(args); err != nil {
		return a.commandUsage(ctx, c, err)
	}
	if c.human {
		return a.writeText(ctx, true, "transparencia-cli "+safe.SanitizeText(a.Version)+"\n")
	}
	if err := writeJSON(ctx, a.Stdout, map[string]string{"name": "transparencia-cli", "version": a.Version}); err != nil {
		return writeError(ctx, a.Stderr, false, err)
	}
	return ExitOK
}

func (a *App) runMCP(ctx context.Context, args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		return a.writeText(ctx, false, commandHelp["mcp"])
	}
	if len(args) > 0 {
		return a.usageError(ctx, EffectiveHumanFlag(args), "mcp does not accept arguments (run 'transparencia help mcp' for usage)")
	}
	if a.RunMCP == nil {
		return writeError(ctx, a.Stderr, false, errors.New("MCP server runner is not configured"))
	}
	if err := a.RunMCP(ctx, a.Portal, a.RPT, a.Stdin, a.Stdout); err != nil {
		return writeError(ctx, a.Stderr, false, err)
	}
	return ExitOK
}

// command declares the flags of one subcommand once and parses them strictly.
type command struct {
	fs        *flag.FlagSet
	boolFlags map[string]bool
	valFlags  map[string]bool
	ints      []intFlag
	human     bool
	timeout   time.Duration
	operand   string // name of the positional argument, or ""
	optional  bool   // the positional argument can be absent
	argument  string
}

type intFlag struct {
	name string
	raw  string
	dst  *int
}

// newCommand registers --human. The flag starts at its effective value so that parse
// errors already use the requested output mode.
func newCommand(name string, args []string) *command {
	c := &command{fs: flag.NewFlagSet(name, flag.ContinueOnError), boolFlags: map[string]bool{}, valFlags: map[string]bool{}}
	c.fs.SetOutput(io.Discard)
	c.boolean(&c.human, "human")
	c.human = EffectiveHumanFlag(args)
	return c
}

// newQuery is newCommand for commands that use the network, which have --timeout.
func newQuery(name string, args []string) *command {
	c := newCommand(name, args)
	c.fs.DurationVar(&c.timeout, "timeout", portal.DefaultTimeout, "")
	c.allow("timeout")
	return c
}

func (c *command) allow(name string) {
	c.valFlags["--"+name], c.valFlags["-"+name] = true, true
}

func (c *command) boolean(dst *bool, name string) {
	c.fs.BoolVar(dst, name, false, "")
	c.boolFlags["--"+name], c.boolFlags["-"+name] = true, true
}

func (c *command) text(dst *string, name string) {
	c.fs.StringVar(dst, name, "", "")
	c.allow(name)
}

// integer registers a strict base-10 integer. dst keeps its value if the flag is absent.
func (c *command) integer(dst *int, name string) {
	c.ints = append(c.ints, intFlag{name: name, dst: dst})
	c.fs.Func(name, "", func(raw string) error {
		for i := range c.ints {
			if c.ints[i].name == name {
				c.ints[i].raw = raw
			}
		}
		return nil
	})
	c.allow(name)
}

// optionalBoolean registers a flag without a default: dst stays nil if the flag is absent.
func (c *command) optionalBoolean(dst **bool, name string) {
	c.fs.BoolFunc(name, "", func(raw string) error {
		v, err := strconv.ParseBool(raw)
		*dst = &v
		return err
	})
	c.boolFlags["--"+name], c.boolFlags["-"+name] = true, true
}

func (c *command) parse(args []string) error {
	pos, err := parseFlags(c.fs, args, c.boolFlags, c.valFlags)
	if err != nil {
		return err
	}
	switch name := c.fs.Name(); {
	case c.operand == "" && len(pos) > 0:
		return &portal.ValidationError{Message: fmt.Sprintf("%s does not accept positional arguments (run 'transparencia help %s')", name, name)}
	case c.optional && len(pos) == 0:
	case c.optional && (len(pos) > 1 || strings.TrimSpace(pos[0]) == ""):
		return &portal.ValidationError{Message: fmt.Sprintf("%s accepts at most one %s (run 'transparencia help %s')", name, c.operand, name)}
	case c.operand != "" && len(pos) != 1:
		return &portal.ValidationError{Message: fmt.Sprintf("%s requires exactly one %s (run 'transparencia help %s')", name, c.operand, name)}
	case c.operand != "":
		c.argument = pos[0]
	}
	if c.valFlags["--timeout"] && c.timeout <= 0 {
		return &portal.ValidationError{Message: "--timeout must be greater than 0"}
	}
	for _, f := range c.ints {
		if f.raw == "" {
			continue
		}
		if *f.dst, err = parseStrictBase10Int(f.raw, f.name); err != nil {
			return err
		}
		if *f.dst == 0 && f.name == "year" {
			return &portal.ValidationError{Message: fmt.Sprintf("--%s must be a year such as 2025", f.name)}
		}
	}
	return nil
}

// runQuery fetches a result within the command timeout and writes it as JSON or text.
func runQuery[T any](ctx context.Context, a *App, c *command, fetch func(context.Context) (T, error), render func(*humanWriter, T)) int {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res, err := fetch(reqCtx)
	if err == nil {
		if c.human {
			var h humanWriter
			render(&h, res)
			err = writeBytesContext(reqCtx, a.Stdout, h.buf.Bytes())
		} else {
			err = writeJSON(reqCtx, a.Stdout, res)
		}
	}
	if err != nil {
		return writeError(ctx, a.Stderr, c.human, err)
	}
	return ExitOK
}

// newSearch declares the flags that every category has.
func newSearch(name string, args []string, q *portal.Query) *command {
	c := newQuery(name, args)
	q.Limit = portal.DefaultLimit
	c.integer(&q.Limit, "limit")
	c.integer(&q.Offset, "offset")
	c.text(&q.Ministry, "ministry")
	c.text(&q.Text, "query")
	return c
}

// runSearch parses the flags and answers a query of one category.
func runSearch[T any](ctx context.Context, a *App, c *command, args []string, q *portal.Query, search func(context.Context, portal.Query) (*portal.Result[T], error), row func(*humanWriter, T)) int {
	if err := c.parse(args); err != nil {
		return a.commandUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, func(ctx context.Context) (*portal.Result[T], error) { return search(ctx, *q) },
		func(h *humanWriter, r *portal.Result[T]) { renderResult(h, r, row) })
}

func (a *App) runCategories(ctx context.Context, args []string) int {
	c := newQuery("categories", args)
	if err := c.parse(args); err != nil {
		return a.commandUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, a.Portal.Categories, renderCategories)
}

func (a *App) runMinistries(ctx context.Context, args []string) int {
	c := newQuery("ministries", args)
	if err := c.parse(args); err != nil {
		return a.commandUsage(ctx, c, err)
	}
	return runQuery(ctx, a, c, a.Portal.Ministries, renderMinistries)
}

func (a *App) runSalaries(ctx context.Context, args []string) int {
	var q portal.Query
	c := newSearch("salaries", args, &q)
	c.integer(&q.Year, "year")
	return runSearch(ctx, a, c, args, &q, a.Portal.Salaries, salaryRow)
}

func (a *App) runAgreements(ctx context.Context, args []string) int {
	var q portal.Query
	c := newSearch("agreements", args, &q)
	c.optionalBoolean(&q.Active, "active")
	return runSearch(ctx, a, c, args, &q, a.Portal.Agreements, agreementRow)
}

func (a *App) runRevolvingDoor(ctx context.Context, args []string) int {
	var q portal.Query
	c := newSearch("revolving-door", args, &q)
	c.text(&q.Company, "company")
	return runSearch(ctx, a, c, args, &q, a.Portal.RevolvingDoor, authorisationRow)
}

func (a *App) runSeverance(ctx context.Context, args []string) int {
	var q portal.Query
	c := newSearch("severance", args, &q)
	return runSearch(ctx, a, c, args, &q, a.Portal.Severance, severanceRow)
}
