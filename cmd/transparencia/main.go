package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/AbrahamCete/transparencia-cli/internal/cli"
	"github.com/AbrahamCete/transparencia-cli/internal/mcp"
	"github.com/AbrahamCete/transparencia-cli/internal/portal"
	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
)

var version = ""

func resolveVersion() string {
	if v := strings.TrimSpace(version); v != "" {
		return v
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := strings.TrimSpace(bi.Main.Version); v != "" && v != "(devel)" {
			return v
		}
		var rev, ts string
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.time":
				ts = s.Value
			}
		}
		if len(rev) >= 12 {
			if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
				return fmt.Sprintf("v0.0.0-%s-%s", parsed.UTC().Format("20060102150405"), rev[:12])
			}
			return rev[:12]
		}
	}
	return "dev"
}

// Memory targets for the garbage collector, which would otherwise let the heap grow to twice
// its live size. The national job catalogue workbooks alone take 36 MB. The server also keeps
// up to 32 MiB of the portal's exports and search pages.
const (
	commandMemoryTarget = 80 << 20
	serverMemoryTarget  = commandMemoryTarget + 32<<20
)

func main() {
	ignoreSIGPIPE()
	log.SetOutput(io.Discard)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	isMCP := len(os.Args) > 1 && os.Args[1] == "mcp"
	grace := 300 * time.Millisecond
	if isMCP {
		grace = 1500 * time.Millisecond
	}
	if _, set := os.LookupEnv("GOMEMLIMIT"); !set {
		target := int64(commandMemoryTarget)
		if isMCP {
			target = serverMemoryTarget
		}
		debug.SetMemoryLimit(target)
	}
	appDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stop()
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-appDone:
			case <-timer.C:
				os.Exit(cli.ExitUpstream)
			}
		case <-appDone:
		}
	}()

	var portalOpts []portal.ClientOption
	var rptOpts []rpt.ClientOption
	if rawEnvURL, ok := os.LookupEnv("TRANSPARENCIA_BASE_URL"); ok {
		validated, err := portal.ValidateLoopbackBaseURL(rawEnvURL)
		if err != nil {
			code := cli.WriteErrorContext(ctx, os.Stderr, cli.EffectiveHumanFlag(os.Args[1:]), err)
			close(appDone)
			os.Exit(code)
		}
		portalOpts = append(portalOpts, portal.WithBaseURL(validated))
		rptOpts = append(rptOpts, rpt.WithBaseURL(validated))
	}

	ver := resolveVersion()
	app := &cli.App{
		Version: ver,
		Portal:  portal.NewClient(portalOpts...),
		RPT:     rpt.NewClient(rptOpts...),
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		RunMCP: func(ctx context.Context, p *portal.Client, r *rpt.Client, in io.Reader, out io.Writer) error {
			return mcp.ServeStdio(ctx, mcp.Clients{Portal: p, RPT: r}, ver, in, out)
		},
	}
	code := app.Run(ctx, os.Args[1:])
	close(appDone)
	os.Exit(code)
}
