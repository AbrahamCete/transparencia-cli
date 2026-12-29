package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/portal"
	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

type harness struct {
	app            *App
	srv            *portaltest.Server // answers all commands but rpt
	rpt            *rpttest.Server    // answers the rpt commands
	stdout, stderr bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{srv: portaltest.New(t), rpt: rpttest.New(t)}
	h.app = &App{
		Version: "0.1.0",
		Portal:  portal.NewClient(portal.WithBaseURL(h.srv.URL), portal.WithRetryDelay(0)),
		RPT:     rpt.NewClient(rpt.WithBaseURL(h.rpt.URL), rpt.WithRetryDelay(0)),
		Stdin:   strings.NewReader(""),
		Stdout:  &h.stdout,
		Stderr:  &h.stderr,
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return h.app.Run(context.Background(), args)
}

var dataCommands = [][]string{
	{"categories"},
	{"ministries"},
	{"salaries", "--ministry", "igualdad"},
	{"agreements", "--ministry=igualdad", "--active"},
	{"revolving-door", "--limit", "1"},
	{"severance"},
}

func TestDataCommandsJSONAndHuman(t *testing.T) {
	h := newHarness(t)
	for _, args := range dataCommands {
		t.Run(args[0], func(t *testing.T) {
			if code := h.run(args...); code != ExitOK || h.stderr.Len() != 0 {
				t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
			}
			var out portal.Provenance
			if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || len(out.Sources) == 0 || out.Sources[0].Attribution != portal.AttributionText || out.Warnings == nil {
				t.Fatalf("output = %s, %v", h.stdout.String(), err)
			}
			if code := h.run(append(args, "--human")...); code != ExitOK {
				t.Fatalf("human exit=%d stderr=%s", code, h.stderr.String())
			}
			human := h.stdout.String()
			for _, want := range []string{"Source: " + portal.AttributionText, portal.LegalNoticeURL, "loopback override active"} {
				if !strings.Contains(human, want) {
					t.Errorf("output lacks %q:\n%s", want, human)
				}
			}
		})
	}
}

func TestHumanOutput(t *testing.T) {
	h := newHarness(t)
	for _, tt := range []struct {
		args string
		want []string
	}{
		{"categories", []string{"salaries          2406 records (needs filters for a complete result)", "severance            2 records: ", "contratos: "}},
		{"ministries", []string{"Ministerio de Igualdad [E05071601]", "[E04585801, E05023901]"}},
		{"salaries --limit 1", []string{"Portal total: 2406  Exported: 2000 (INCOMPLETE)", "Warning [truncated]: INCOMPLETE", "Next page: --offset 1", "2025     60000.00 EUR  EMBAJADOR EN PAÍS 0 "}},
		{"salaries --query presidente", []string{"Portal total: 2406  Exported: 2406 (complete)", "2025     95943.96 EUR  PRESIDENTE DEL GOBIERNO"}},
		{"agreements --query malaga --limit 1", []string{"Portal total: 9  Exported: 9 (complete)", "Preselected by the portal's own search for \"málaga malaga\" from 2104 records"}},
		{"salaries --ministry igualdad", []string{"Exported: 2 (complete)", "Ministry: Ministerio de Igualdad", "2024              N/A  Secretaria de Estado"}},
		{"agreements --ministry igualdad", []string{"[Convenio; active] CONVENIO CON LA UNIVERSIDAD", "[Convenio; not active] CONVENIO DE 2015"}},
		{"revolving-door --company telefonica --limit 1", []string{"Matched: 2", "2025-02-25  EJEMPLO UNO, ANA: Miembro del Consejo Asesor", "on 2024-12-04"}},
		{"severance", []string{"22345.21 EUR in total, 6910.89 EUR per month, paid from 2021-08-01 to 2021-11-07", "to N/A, left office on 2020-12-15"}},
	} {
		if code := h.run(append(strings.Fields(tt.args), "--human")...); code != ExitOK {
			t.Errorf("%s: exit=%d stderr=%s", tt.args, code, h.stderr.String())
		}
		for _, want := range tt.want {
			if !strings.Contains(h.stdout.String(), want) {
				t.Errorf("%s lacks %q:\n%.1500s", tt.args, want, h.stdout.String())
			}
		}
	}
}

func TestTruncationIsVisibleInJSON(t *testing.T) {
	h := newHarness(t)
	if code := h.run("salaries", "--limit", "1"); code != ExitOK {
		t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
	}
	for _, want := range []string{`"portal_total": 2406`, `"exported_rows": 2000`, `"truncated": true`, `"code": "truncated"`} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("output lacks %s:\n%s", want, h.stdout.String())
		}
	}
}

func TestEveryFlagReachesTheQuery(t *testing.T) {
	h := newHarness(t)
	for _, tt := range []struct{ args, want string }{
		{"salaries --ministry exteriores --year 2025 --limit 1 --offset 7", `"gross_annual_pay_eur": 60104`},
		{"salaries --year 2025 --query policia", `"total_matched": 0`},
		{"salaries --year 2024 --query policia", `"total_matched": 1`},
		{"agreements --ministry igualdad --active", `"portal_total": 2`},
		{"agreements --ministry igualdad --active=true", `"portal_total": 2`},
		{"agreements --ministry igualdad --active=false", `"portal_total": 1`},
		{"agreements --ministry igualdad", `"portal_total": 3`},
		{"agreements --active --query malaga", `"portal_search_term": "málaga malaga"`},
		{"revolving-door --ministry interior", `"portal_total": 1`},
		{"revolving-door --company reingreso", `"total_matched": 1`},
		{"revolving-door --query embajadora --timeout 30s", `"total_matched": 1`},
		{"severance --ministry EA0008567 --query gabinete", `"total_matched": 1`},
	} {
		if code := h.run(strings.Fields(tt.args)...); code != ExitOK || !strings.Contains(h.stdout.String(), tt.want) {
			t.Errorf("%s: exit=%d, lacks %s:\n%.1500s%s", tt.args, code, tt.want, h.stdout.String(), h.stderr.String())
		}
	}
}

func TestUpstreamTextIsMadeSafe(t *testing.T) {
	h := newHarness(t)
	h.srv.SetRecords(portaltest.Agreements, portaltest.Agreement("a\u0086\u202eb\nc", "M", "", true))
	h.run("agreements")
	if out := h.stdout.String(); strings.ContainsAny(out, "\u0086\u202e") || !strings.Contains(out, `\u202e`) {
		t.Errorf("JSON output = %q", out)
	}
	h.run("agreements", "--human")
	if out := h.stdout.String(); strings.ContainsAny(out, "\u0086\u202e") || !strings.Contains(out, "] ab c (M)") {
		t.Errorf("human output = %q", out)
	}
}

// TestUnterminatedEscapeHidesNoOtherField covers an OSC sequence without its end, which
// would swallow the rest of a line that is sanitized as a whole.
func TestUnterminatedEscapeHidesNoOtherField(t *testing.T) {
	var w humanWriter
	title, ministry := "Title \x1b]0;evil", "Ministry"
	agreementRow(&w, portal.Agreement{Title: &title, Ministry: &ministry})
	if got := w.buf.String(); got != "  [N/A; status N/A] Title  (Ministry)\n" {
		t.Errorf("line = %q", got)
	}
}

func TestInvalidInputExitsTwoWithoutIO(t *testing.T) {
	h := newHarness(t)
	for name, args := range map[string][]string{
		"unknown command":      {"contracts"},
		"unknown flag":         {"salaries", "--all"},
		"flag of another":      {"severance", "--year", "2025"},
		"company elsewhere":    {"salaries", "--company", "x"},
		"active elsewhere":     {"salaries", "--active"},
		"positional":           {"salaries", "igualdad"},
		"positional after --":  {"salaries", "--", "igualdad"},
		"categories argument":  {"categories", "x"},
		"ministries flag":      {"ministries", "--limit", "3"},
		"repeated value flag":  {"salaries", "--year", "2024", "--year", "2024"},
		"repeated alias":       {"salaries", "--year", "2024", "-year=2024"},
		"repeated bool flag":   {"version", "--human", "--human=false"},
		"repeated active":      {"agreements", "--active", "--active=false"},
		"bad bool":             {"agreements", "--active=maybe"},
		"flag without value":   {"salaries", "--ministry"},
		"flag eats flag":       {"salaries", "--ministry", "--human"},
		"empty value":          {"salaries", "--ministry", ""},
		"invisible value":      {"salaries", "--ministry", "\u200b"},
		"punctuation":          {"salaries", "--query", "..."},
		"BiDi value":           {"salaries", "--query", "Mad\u202erid"},
		"control value":        {"salaries", "--query", "a\x07b"},
		"invalid UTF-8":        {"salaries", "--query", "a\xff"},
		"long value":           {"revolving-door", "--company", strings.Repeat("a", 101)},
		"zero limit":           {"salaries", "--limit", "0"},
		"large limit":          {"salaries", "--limit", "501"},
		"padded limit":         {"salaries", "--limit", "010"},
		"overflowing limit":    {"salaries", "--limit", "99999999999999999999"},
		"negative offset":      {"salaries", "--offset=-1"},
		"zero year":            {"salaries", "--year", "0"},
		"short year":           {"salaries", "--year", "25"},
		"zero timeout":         {"salaries", "--timeout", "0s"},
		"bad timeout":          {"salaries", "--timeout", "soon"},
		"mcp arguments":        {"mcp", "--human"},
		"help topic":           {"help", "contracts"},
		"help with two topics": {"help", "salaries", "severance"},
		"version argument":     {"version", "x"},
	} {
		if code := h.run(args...); code != ExitUsage || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), "rror") {
			t.Errorf("%s: exit=%d stdout=%q stderr=%q", name, code, h.stdout.String(), h.stderr.String())
		}
	}
	for _, args := range [][]string{
		{"categories", "--help"}, {"ministries", "-h"}, {"salaries", "--help"},
		{"agreements", "-h"}, {"revolving-door", "--help"}, {"severance", "--help"},
		{"version", "--help"}, {"mcp", "--help"}, {"help", "--help"},
	} {
		if code := h.run(args...); code != ExitOK || h.stderr.Len() != 0 || !strings.Contains(h.stdout.String(), "Usage:") {
			t.Errorf("%v: exit=%d stdout=%q stderr=%q", args, code, h.stdout.String(), h.stderr.String())
		}
	}
	if code := h.run("help", "rpt", "nope"); code != ExitUsage || !strings.Contains(h.stderr.String(), `unknown help topic \"rpt nope\"`) {
		t.Errorf("help rpt nope: exit=%d stderr=%q", code, h.stderr.String())
	}
	if n := h.srv.Hits.Load() + h.rpt.Hits.Load(); n != 0 {
		t.Fatalf("invalid input made %d requests", n)
	}
}

func TestAmbiguousMinistryExitsTwo(t *testing.T) {
	h := newHarness(t)
	if code := h.run("salaries", "--ministry", "presidencia"); code != ExitUsage || !strings.Contains(h.stderr.String(), "Presidencia del Gobierno;") {
		t.Errorf("exit=%d stderr=%s", code, h.stderr.String())
	}
}

func TestExitCodes(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header string
		exit   int
		code   string
	}{
		{"missing file", 404, "", ExitUpstream, "upstream_error"},
		{"rate limited", 429, "3", ExitUpstream, "rate_limited"},
		{"blocked", 403, "", ExitUpstream, "rate_limited"},
		{"server error", 500, "", ExitUpstream, "upstream_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.srv.Before = func(w http.ResponseWriter, _ *http.Request) bool {
				if tt.header != "" {
					w.Header().Set("Retry-After", tt.header)
				}
				w.WriteHeader(tt.status)
				return true
			}
			if code := h.run("ministries"); code != tt.exit {
				t.Fatalf("exit = %d", code)
			}
			var env cliErrorEnvelope
			if err := json.Unmarshal(h.stderr.Bytes(), &env); err != nil || env.Error.Code != tt.code || env.Error.RetryAfter != tt.header {
				t.Fatalf("stderr = %s", h.stderr.String())
			}
			h.run("ministries", "--human")
			if !strings.HasPrefix(h.stderr.String(), "Error: ") {
				t.Fatalf("human stderr = %s", h.stderr.String())
			}
		})
	}
}

func TestNotFoundExitsThree(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"salaries", "--ministry", "Atlantis"}, {"severance", "--ministry", "E99999999"}} {
		if code := h.run(args...); code != ExitNotFound || !strings.Contains(h.stderr.String(), `"not_found"`) || h.stdout.Len() != 0 {
			t.Errorf("%v: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
}

func TestTimeoutFlag(t *testing.T) {
	h := newHarness(t)
	h.srv.Before = func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return true }
	if code := h.run("salaries", "--timeout", "50ms"); code != ExitUpstream || !strings.Contains(h.stderr.String(), `"timeout"`) {
		t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
	}
}

func TestSecretsInArgumentsAreNotEchoed(t *testing.T) {
	h := newHarness(t)
	const secret = "Bear\u202eer secret123"
	for _, args := range [][]string{{secret}, {"help", secret}, {"severance", "--" + secret}, {"severance", "--" + secret + "=x"}, {"severance", "--timeout", "Bearer secret123"}, {"salaries", "--ministry", secret}} {
		if code := h.run(args...); code != ExitUsage || strings.Contains(h.stderr.String(), "secret123") {
			t.Errorf("%q: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
}

func TestHelpCoversEveryCommand(t *testing.T) {
	h := newHarness(t)
	if h.run() != ExitOK || h.run("--help") != ExitOK {
		t.Fatal("general help failed")
	}
	usage := h.stdout.String()
	for _, cmd := range []string{"categories", "ministries", "salaries", "agreements", "revolving-door", "severance", "rpt", "mcp", "version", "help"} {
		if !strings.Contains(usage, "\n  "+cmd) {
			t.Errorf("usage does not list %s", cmd)
		}
		if code := h.run("help", cmd); code != ExitOK || !strings.HasPrefix(h.stdout.String(), "Usage: transparencia "+cmd) {
			t.Errorf("help %s: exit=%d %s", cmd, code, h.stdout.String())
		}
	}
	if !strings.Contains(usage, portal.LegalNoticeURL) || !strings.Contains(usage, portal.AttributionText) {
		t.Error("usage lacks the source")
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	h.run("version")
	var v map[string]string
	if err := json.Unmarshal(h.stdout.Bytes(), &v); err != nil || v["version"] != "0.1.0" || v["name"] != "transparencia-cli" {
		t.Fatalf("version = %s", h.stdout.String())
	}
	if h.run("--version", "--human"); h.stdout.String() != "transparencia-cli 0.1.0\n" {
		t.Fatalf("version = %q", h.stdout.String())
	}
}

func TestMCPWiring(t *testing.T) {
	h := newHarness(t)
	if code := h.run("mcp"); code != ExitUpstream {
		t.Fatalf("missing runner: exit=%d", code)
	}
	for _, tt := range []struct {
		err  error
		code int
	}{{nil, ExitOK}, {io.ErrClosedPipe, ExitUpstream}} {
		h.app.RunMCP = func(_ context.Context, p *portal.Client, r *rpt.Client, _ io.Reader, _ io.Writer) error {
			if p != h.app.Portal || r != h.app.RPT {
				t.Error("wrong clients")
			}
			return tt.err
		}
		if code := h.run("mcp"); code != tt.code {
			t.Errorf("runner error %v: exit=%d", tt.err, code)
		}
	}
}

func TestEffectiveHumanFlag(t *testing.T) {
	for args, want := range map[string]bool{"": false, "--human": true, "-human": true, "--human=false": false, "--human=1": true, "-- --human": false} {
		if got := EffectiveHumanFlag(strings.Fields(args)); got != want {
			t.Errorf("%q = %v", args, got)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestOutputFailureExitsOne(t *testing.T) {
	h := newHarness(t)
	h.app.Stdout = failingWriter{}
	for _, args := range append(dataCommands, []string{"version"}, []string{"help"}) {
		if code := h.run(args...); code != ExitUpstream || h.stderr.Len() == 0 {
			t.Errorf("%v: exit=%d", args, code)
		}
	}
}

func TestBlockedWritersRespectContext(t *testing.T) {
	r, w := io.Pipe() // nobody reads
	defer r.Close()
	h := newHarness(t)
	h.app.Stdout, h.app.Stderr = w, w
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(30*time.Millisecond, cancel)
	done := make(chan int, 1)
	go func() { done <- h.app.Run(ctx, []string{"help"}) }()
	select {
	case code := <-done:
		if code != ExitUpstream {
			t.Fatalf("exit = %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked output ignores cancellation")
	}
}
