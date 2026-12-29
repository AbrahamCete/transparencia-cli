package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

// runRPT runs a command of the rpt group.
func (h *harness) runRPT(args ...string) int {
	return h.run(append([]string{"rpt"}, args...)...)
}

var rptCommands = [][]string{
	{"search", "--ministry", "MAPA", "--limit=2"},
	{"post", "5448674"},
	{"post", "4901697", "--kind", "pl", "--ministry", "50244"},
	{"vacancies", "--ministry", "hacienda"},
	{"stats", "--by", "group"},
	{"keys", "EX11"},
	{"keys"},
}

func TestRPTDataCommandsJSONAndHuman(t *testing.T) {
	h := newHarness(t)
	for _, args := range append(rptCommands, []string{"info"}) {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if code := h.runRPT(args...); code != ExitOK || h.stderr.Len() != 0 {
				t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
			}
			var out struct {
				Warnings []rpt.Warning `json:"warnings"`
				Sources  []rpt.Source  `json:"sources"`
			}
			if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || len(out.Sources) == 0 || out.Sources[0].Attribution != rpt.AttributionText {
				t.Fatalf("output = %s, %v", h.stdout.String(), err)
			}
			if out.Warnings[0].Code != "vacancy_status_not_legal" || !strings.Contains(out.Warnings[0].Message, "no se corresponde estrictamente con situaciones jurídicas") {
				t.Errorf("warnings = %+v", out.Warnings)
			}
			if code := h.runRPT(append(args, "--human")...); code != ExitOK {
				t.Fatalf("human exit=%d stderr=%s", code, h.stderr.String())
			}
			wants := []string{"Source: " + rpt.AttributionText, rpt.LegalNoticeURL, "Last-Modified: ", "loopback override active", "no se corresponde estrictamente con situaciones jurídicas"}
			if args[0] != "info" {
				wants = append(wants, "Data date: 2026-10-01", "Last-Modified: 2026-10-14T11:50:28Z")
			}
			for _, want := range wants {
				if !strings.Contains(h.stdout.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, h.stdout.String())
				}
			}
		})
	}
}

func TestRPTEveryFlagReachesTheQuery(t *testing.T) {
	h := newHarness(t)
	for _, tt := range []struct{ args, want string }{
		{"search --kind pl", `"returned": 3`},
		{"search --province 01", `"code": "5448939"`},
		{"search --level 30", `"code": "5448674"`},
		{"search --group C1C2", `"code": "5500001"`},
		{"search --status V --limit 1", `"truncated": true`},
		{"search --query veterinaria", `"returned": 1`},
		{"post 1000214", `"code_in_both_kinds"`},
		{"post 1000214 --kind pl", `"professional_group": "I1"`},
		{"vacancies --kind pf --province Madrid", `"pl": null`},
		{"stats --by level --kind pf", `"key": "30"`},
		{"keys G1 --kind pl", `"description": "GRUPO PROFESIONAL 1"`},
		{"keys V --ministry MAPA --kind pf", `"section": "ESTADOS"`},
	} {
		if code := h.runRPT(strings.Fields(tt.args)...); code != ExitOK || !strings.Contains(h.stdout.String(), tt.want) {
			t.Errorf("%s: exit=%d, lacks %s:\n%s%s", tt.args, code, tt.want, h.stdout.String(), h.stderr.String())
		}
	}
}

func TestRPTHumanOutputNeverOffersVacantPosts(t *testing.T) {
	h := newHarness(t)
	h.runRPT("search", "--status", "V", "--human")
	out := h.stdout.String()
	if n := strings.Count(out, "V (marked vacant; not an open job offer)"); n != 4 {
		t.Errorf("%d posts have the note:\n%s", n, out)
	}
	if !strings.Contains(out, "level 24 | specific supplement 20090.56 EUR | group A1A2") || !strings.Contains(out, "professional group M1 | specialty 0138") {
		t.Errorf("output = %s", out)
	}
	h.runRPT("post", "5448674", "--human")
	if out := h.stdout.String(); !strings.Contains(out, "Group:                   N/A") || !strings.Contains(out, "NV (not vacant)") {
		t.Errorf("output = %s", out)
	}
	// A body without labour staff has no workbook of that kind, and still cites the source.
	if code := h.runRPT("vacancies", "--ministry", "mhac", "--kind", "pl", "--human"); code != ExitOK || !strings.Contains(h.stdout.String(), "no_workbook") || !strings.Contains(h.stdout.String(), "Source: "+rpt.AttributionText) {
		t.Errorf("exit = %d, output = %s", code, h.stdout.String())
	}
}

func TestRPTUpstreamTextIsMadeSafe(t *testing.T) {
	h := newHarness(t)
	row := rpttest.PF("50244", "28", "7", "a\u0085\u202eb\nc", "30", 1, "A1", "V")
	h.rpt.SetBody(rpttest.NationalPF, rpttest.National(rpttest.HeaderPF, rpttest.KeysPF(), row))
	h.runRPT("post", "7")
	if out := h.stdout.String(); strings.ContainsAny(out, "\u0085\u202e") || !strings.Contains(out, `\u202e`) {
		t.Errorf("JSON output = %q", out)
	}
	h.runRPT("post", "7", "--human")
	if out := h.stdout.String(); strings.ContainsAny(out, "\u0085\u202e") || !strings.Contains(out, "b c LARGA") {
		t.Errorf("human output = %q", out)
	}
}

func TestRPTInvalidInputExitsTwoWithoutIO(t *testing.T) {
	h := newHarness(t)
	for name, args := range map[string][]string{
		"no subcommand":         {},
		"only a flag":           {"--human"},
		"unknown subcommand":    {"trips"},
		"--help with argument":  {"--help", "search"},
		"repeated bool flag":    {"info", "--human", "--human=false"},
		"active publicity flag": {"search", "--offset", "1"},
		"unknown flag":          {"search", "--all"},
		"positional":            {"search", "madrid"},
		"positional after --":   {"info", "--", "madrid"},
		"no code":               {"post"},
		"two codes":             {"post", "1", "2"},
		"code with letters":     {"post", "54x"},
		"two keys":              {"keys", "D7", "1.1"},
		"empty key":             {"keys", ""},
		"BiDi key":              {"keys", "a\u202eb"},
		"invisible key":         {"keys", " "},
		"BiDi ministry":         {"search", "--ministry", "a\u202eb"},
		"ambiguous ministry":    {"vacancies", "--ministry", "agencia estatal"},
		"long query":            {"search", "--query", strings.Repeat("a", 101)},
		"punctuation only":      {"search", "--query", "..."},
		"repeated value flag":   {"search", "--kind", "pf", "--kind", "pf"},
		"repeated alias":        {"search", "--kind", "pf", "-kind=pf"},
		"bad bool":              {"info", "--human=maybe"},
		"flag without value":    {"search", "--province"},
		"flag eats flag":        {"search", "--province", "--human"},
		"empty value":           {"search", "--province", ""},
		"control value":         {"search", "--province", "a\x07b"},
		"invalid UTF-8":         {"search", "--province", "a\xff"},
		"unknown province":      {"search", "--province", "Lisboa"},
		"unknown kind":          {"search", "--kind", "civil"},
		"unknown status":        {"search", "--status", "vacant"},
		"zero level":            {"search", "--level", "0"},
		"large level":           {"search", "--level", "31"},
		"level of labour":       {"search", "--level", "20", "--kind", "pl"},
		"zero limit":            {"search", "--limit", "0"},
		"large limit":           {"search", "--limit", "501"},
		"padded limit":          {"search", "--limit", "010"},
		"overflowing limit":     {"search", "--limit", "99999999999999999999"},
		"stats without by":      {"stats"},
		"unknown dimension":     {"stats", "--by", "city"},
		"zero timeout":          {"info", "--timeout", "0s"},
		"bad timeout":           {"info", "--timeout", "soon"},
	} {
		if code := h.runRPT(args...); code != ExitUsage || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), "rror") {
			t.Errorf("%s: exit=%d stdout=%q stderr=%q", name, code, h.stdout.String(), h.stderr.String())
		}
	}
	if n := h.srv.Hits.Load() + h.rpt.Hits.Load(); n != 0 {
		t.Fatalf("invalid input made %d requests", n)
	}
}

func TestRPTExitCodes(t *testing.T) {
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
			h.rpt.Before = func(w http.ResponseWriter, _ *http.Request) bool {
				if tt.header != "" {
					w.Header().Set("Retry-After", tt.header)
				}
				w.WriteHeader(tt.status)
				return true
			}
			if code := h.runRPT("info"); code != tt.exit {
				t.Fatalf("exit = %d", code)
			}
			var env cliErrorEnvelope
			if err := json.Unmarshal(h.stderr.Bytes(), &env); err != nil || env.Error.Code != tt.code || env.Error.RetryAfter != tt.header {
				t.Fatalf("stderr = %s", h.stderr.String())
			}
			h.runRPT("info", "--human")
			if !strings.HasPrefix(h.stderr.String(), "Error: ") {
				t.Fatalf("human stderr = %s", h.stderr.String())
			}
		})
	}
}

func TestRPTNotFoundExitsThree(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"post", "1"}, {"post", "5448674", "--ministry", "MAPA"}, {"keys", "ZZZ"}, {"vacancies", "--ministry", "atlantis"}} {
		if code := h.runRPT(args...); code != ExitNotFound || !strings.Contains(h.stderr.String(), `"not_found"`) || h.stdout.Len() != 0 {
			t.Errorf("%v: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
}

func TestRPTTimeoutFlag(t *testing.T) {
	h := newHarness(t)
	h.rpt.Before = func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return true }
	if code := h.runRPT("info", "--timeout", "50ms"); code != ExitUpstream || !strings.Contains(h.stderr.String(), `"timeout"`) {
		t.Fatalf("exit=%d stderr=%s", code, h.stderr.String())
	}
}

func TestRPTSecretsInArgumentsAreNotEchoed(t *testing.T) {
	h := newHarness(t)
	const secret = "Bear\u202eer secret123"
	for _, args := range [][]string{{secret}, {"info", "--" + secret}, {"info", "--" + secret + "=x"}, {"info", "--timeout", "Bearer secret123"}, {"keys", secret}, {"search", "--ministry", secret}} {
		if code := h.runRPT(args...); code != ExitUsage || strings.Contains(h.stderr.String(), "secret123") {
			t.Errorf("%q: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
}

func TestRPTOutputFailureExitsOne(t *testing.T) {
	h := newHarness(t)
	h.app.Stdout = failingWriter{}
	for _, args := range append(rptCommands, []string{"--help"}, []string{"search", "--help"}) {
		if code := h.runRPT(args...); code != ExitUpstream || h.stderr.Len() == 0 {
			t.Errorf("%v: exit=%d", args, code)
		}
	}
}

func TestRPTHelp(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"help", "rpt"}, {"rpt", "--help"}, {"rpt", "-h"}} {
		if code := h.run(args...); code != ExitOK || h.stderr.Len() != 0 || h.stdout.String() != rptHelp {
			t.Errorf("%v: exit=%d stdout=%q stderr=%q", args, code, h.stdout.String(), h.stderr.String())
		}
	}
	for _, want := range []string{"Status V is not a job offer", "no se corresponde estrictamente con situaciones\n  jurídicas"} {
		if !strings.Contains(rptHelp, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	for _, cmd := range []string{"search", "post", "vacancies", "stats", "keys", "info"} {
		if !strings.Contains(rptHelp, "\n  "+cmd) {
			t.Errorf("rpt help does not list %s", cmd)
		}
		for _, args := range [][]string{{"help", "rpt", cmd}, {"rpt", cmd, "--help"}, {"rpt", cmd, "-h"}, {"rpt", cmd, "--human", "-h"}} {
			if code := h.run(args...); code != ExitOK || h.stderr.Len() != 0 || !strings.HasPrefix(h.stdout.String(), "Usage: transparencia rpt "+cmd) {
				t.Errorf("%v: exit=%d stdout=%q stderr=%q", args, code, h.stdout.String(), h.stderr.String())
			}
		}
	}
	for _, args := range [][]string{{"help", "rpt", "trips"}, {"help", "rpt", "search", "post"}, {"help", "search"}, {"rpt", "search", "--bogus", "--help"}} {
		if code := h.run(args...); code != ExitUsage || h.stdout.Len() != 0 {
			t.Errorf("%v: exit=%d stdout=%q", args, code, h.stdout.String())
		}
	}
	if n := h.srv.Hits.Load() + h.rpt.Hits.Load(); n != 0 {
		t.Errorf("help made %d requests", n)
	}
}

func TestRPTWithoutKnownSubcommandNamesTheChoices(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{}, {"trips"}} {
		if code := h.runRPT(args...); code != ExitUsage || !strings.Contains(h.stderr.String(), rptSubcommands) || !strings.Contains(h.stderr.String(), "transparencia help rpt") {
			t.Errorf("%v: exit=%d stderr=%s", args, code, h.stderr.String())
		}
	}
	// Errors name the full command.
	if h.runRPT("post"); !strings.Contains(h.stderr.String(), "rpt post requires exactly one post code (run 'transparencia help rpt post')") {
		t.Errorf("stderr=%s", h.stderr.String())
	}
}

// Each group of commands only contacts its own part of the portal.
func TestCommandGroupsUseTheirOwnClient(t *testing.T) {
	h := newHarness(t)
	if code := h.runRPT("info"); code != ExitOK || h.srv.Hits.Load() != 0 || h.rpt.Hits.Load() == 0 {
		t.Errorf("rpt info: exit=%d, %d and %d requests", code, h.srv.Hits.Load(), h.rpt.Hits.Load())
	}
	before := h.rpt.Hits.Load()
	if code := h.run("severance"); code != ExitOK || h.srv.Hits.Load() == 0 || h.rpt.Hits.Load() != before {
		t.Errorf("severance: exit=%d, %d and %d requests", code, h.srv.Hits.Load(), h.rpt.Hits.Load())
	}
}
