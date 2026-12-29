package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/portal"
	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

func handshakeLines() []string {
	return []string{
		fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":%s}`, initParamsJSON("2025-06-18")),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}
}

func callLine(id int, name, args string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, args)
}

// callTool returns the decoded tool payload and its isError flag.
func callTool(t *testing.T, c Clients, name, args string) (map[string]any, bool) {
	t.Helper()
	params := fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, args)
	id := json.RawMessage(`1`)
	run, invalid := prepareToolCall(id, json.RawMessage(params))
	if invalid != nil {
		t.Fatalf("%s %s: %+v", name, args, invalid)
	}
	resp := runToolCall(context.Background(), c, id, run, 0)
	res, ok := resp.Result.(toolCallResult)
	if !ok || len(res.Content) != 1 {
		t.Fatalf("%s %s: %+v", name, args, resp)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &out); err != nil {
		t.Fatal(err)
	}
	return out, res.IsError
}

func TestToolsReturnDataWithAttribution(t *testing.T) {
	m := newMock(t)
	tests := []struct {
		name, args, key string
		want            any
	}{
		{"transparencia_salaries", `{"ministry":"Presidencia del Gobierno"}`, "portal_total", 2.0},
		{"transparencia_salaries", `{"ministry":"E05071601","year":2025}`, "total_matched", 1.0},
		{"transparencia_salaries", `{}`, "truncated", true},
		{"transparencia_agreements", `{"ministry":"igualdad"}`, "portal_total", 3.0},
		{"transparencia_agreements", `{"ministry":"igualdad","active":true}`, "portal_total", 2.0},
		{"transparencia_agreements", `{"ministry":"igualdad","active":false}`, "portal_total", 1.0},
		{"transparencia_agreements", `{"active":true,"query":"málaga"}`, "total_matched", 6.0},
		{"transparencia_revolving_door", `{"company":"telefonica","limit":1}`, "next_offset", 1.0},
		{"transparencia_revolving_door", `{"query":"embajadora"}`, "total_matched", 1.0},
		{"transparencia_severance", `{"limit":1,"offset":1}`, "returned", 1.0},
	}
	c := m.clients()
	for _, tt := range tests {
		out, isErr := callTool(t, c, tt.name, tt.args)
		if isErr || out[tt.key] != tt.want {
			t.Errorf("%s %s: %s = %v, want %v", tt.name, tt.args, tt.key, out[tt.key], tt.want)
		}
		sources, _ := out["sources"].([]any)
		if len(sources) == 0 {
			t.Errorf("%s: no sources", tt.name)
			continue
		}
		src, _ := sources[0].(map[string]any)
		if src["attribution"] != portal.AttributionText || src["legal_notice"] != portal.LegalNoticeURL {
			t.Errorf("%s: source = %v", tt.name, src)
		}
		if _, ok := out["warnings"].([]any); !ok {
			t.Errorf("%s: warnings must always be an array: %v", tt.name, out["warnings"])
		}
	}
}

func TestInvalidArgumentsAreRejectedBeforeIO(t *testing.T) {
	bad := []struct{ name, args string }{
		{"unknown_tool", `{}`},
		{"transparencia_salaries", `{"limit":501}`},
		{"transparencia_salaries", `{"limit":0}`},
		{"transparencia_salaries", `{"limit":1.0}`},
		{"transparencia_salaries", `{"limit":"5"}`},
		{"transparencia_salaries", `{"offset":-1}`},
		{"transparencia_salaries", `{"year":0}`},
		{"transparencia_salaries", `{"year":"2024"}`},
		{"transparencia_salaries", `{"year":1999}`},
		{"transparencia_salaries", `{"ministry":""}`},
		{"transparencia_salaries", `{"ministry":null}`},
		{"transparencia_salaries", `{"ministry":["Igualdad"]}`},
		{"transparencia_salaries", `{"active":true}`},
		{"transparencia_salaries", `{"company":"x"}`},
		{"transparencia_salaries", `{"bogus":1}`},
		{"transparencia_agreements", `{"active":"yes"}`},
		{"transparencia_agreements", `{"active":1}`},
		{"transparencia_agreements", `{"active":null}`},
		{"transparencia_agreements", `{"year":2024}`},
		{"transparencia_agreements", `{"query":"\u200b"}`},
		{"transparencia_agreements", `{"query":"\u0301"}`},
		{"transparencia_agreements", `{"query":"..."}`},
		{"transparencia_agreements", `{"query":"a\u202eb"}`},
		{"transparencia_revolving_door", `{"company":7}`},
		{"transparencia_revolving_door", `{"company":"` + strings.Repeat("a", 101) + `"}`},
		{"transparencia_severance", `{"company":"x"}`},
		{"rpt_search_posts", `{}`}, // the names of rpt-cli are not aliases
		{"transparencia_rpt_get_post", `{}`},
		{"transparencia_rpt_get_post", `{"code":""}`},
		{"transparencia_rpt_get_post", `{"code":null}`},
		{"transparencia_rpt_get_post", `{"code":5448674}`},
		{"transparencia_rpt_get_post", `{"code":"x"}`},
		{"transparencia_rpt_get_post", `{"code":"123456789"}`},
		{"transparencia_rpt_get_post", `{"code":"1","limit":2}`},
		{"transparencia_rpt_search_posts", `{"kind":"PF"}`},
		{"transparencia_rpt_search_posts", `{"kind":["pf"]}`},
		{"transparencia_rpt_search_posts", `{"level":0}`},
		{"transparencia_rpt_search_posts", `{"level":31}`},
		{"transparencia_rpt_search_posts", `{"level":20.0}`},
		{"transparencia_rpt_search_posts", `{"level":"20"}`},
		{"transparencia_rpt_search_posts", `{"level":20,"kind":"pl"}`},
		{"transparencia_rpt_search_posts", `{"limit":0}`},
		{"transparencia_rpt_search_posts", `{"limit":501}`},
		{"transparencia_rpt_search_posts", `{"status":"vacant"}`},
		{"transparencia_rpt_search_posts", `{"group":"A1/A2"}`},
		{"transparencia_rpt_search_posts", `{"province":"Lisboa"}`},
		{"transparencia_rpt_search_posts", `{"query":"\u200b"}`},
		{"transparencia_rpt_search_posts", `{"query":"\u0301"}`},
		{"transparencia_rpt_search_posts", `{"ministry":"a\u202eb"}`},
		{"transparencia_rpt_search_posts", `{"ministry":"agencia"}`},
		{"transparencia_rpt_vacancy_summary", `{"bogus":1}`},
		{"transparencia_rpt_vacancy_summary", `{"ministry":"ministerio"}`},
		{"transparencia_rpt_explain_key", `{}`},
		{"transparencia_rpt_explain_key", `{"code":true}`},
	}
	m := newMock(t)
	for start := 0; start < len(bad); start += maxInflightToolCalls {
		batch := bad[start:min(start+maxInflightToolCalls, len(bad))]
		lines := handshakeLines()
		for i, b := range batch {
			lines = append(lines, callLine(100+i, b.name, b.args))
		}
		resps, err := runMCP(t, m, defaultServeOptions(), lines...)
		if err != nil {
			t.Fatalf("serveStdio: %v", err)
		}
		for i, b := range batch {
			if r := byID(resps, fmt.Sprint(100+i)); r == nil || r.Error == nil || r.Error.Code != -32602 {
				t.Errorf("%s %s: %+v", b.name, b.args, r)
			}
		}
	}
	if n := m.Hits.Load() + m.rpt.Hits.Load(); n != 0 {
		t.Fatalf("rejected arguments made %d requests", n)
	}
}

func TestToolErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		code   string
	}{
		{"missing file", http.StatusNotFound, "upstream_error"},
		{"rate limit", http.StatusTooManyRequests, "rate_limited"},
		{"server error", http.StatusBadGateway, "upstream_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMock(t)
			m.Before = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(tt.status); return true }
			out, isErr := callTool(t, m.clients(), "transparencia_severance", `{}`)
			body, _ := out["error"].(map[string]any)
			if !isErr || body["code"] != tt.code || strings.Contains(fmt.Sprint(body), "127.0.0.1") {
				t.Fatalf("result = %v", out)
			}
		})
	}
}

func TestUnknownMinistryIsAToolError(t *testing.T) {
	out, isErr := callTool(t, newMock(t).clients(), "transparencia_severance", `{"ministry":"Atlantis"}`)
	if body, _ := out["error"].(map[string]any); !isErr || body["code"] != "not_found" {
		t.Errorf("result = %v", out)
	}
}

func TestDescriptionsWarnAboutTruncation(t *testing.T) {
	for _, tool := range portalTools() {
		for _, want := range []string{"2,000 rows", "truncated", "portal_total"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("%s does not mention %q", tool.Name, want)
			}
		}
	}
}

func TestSchemasAreClosedAndPatternsCompile(t *testing.T) {
	for _, tool := range listTools() {
		schema := tool.InputSchema
		if schema["additionalProperties"] != false || schema["type"] != "object" {
			t.Errorf("%s schema is open", tool.Name)
		}
		if _, ok := toolHandlers[tool.Name]; !ok {
			t.Errorf("%s has no handler", tool.Name)
		}
		for name, p := range schema["properties"].(props) {
			prop := p.(props)
			if prop["description"] == "" {
				t.Errorf("%s.%s has no description", tool.Name, name)
			}
			if pattern, ok := prop["pattern"].(string); ok {
				regexp.MustCompile(pattern)
			}
		}
	}
	if len(listTools()) != len(toolHandlers) {
		t.Error("tools and handlers differ")
	}
}

func TestInitializeRequiresEveryField(t *testing.T) {
	for _, params := range []string{
		`{"capabilities":{},"clientInfo":{"name":"a","version":"1"}}`,
		`{"protocolVersion":"2025-06-18","clientInfo":{"name":"a","version":"1"}}`,
		`{"protocolVersion":"2025-06-18","capabilities":[],"clientInfo":{"name":"a","version":"1"}}`,
		`{"protocolVersion":"2025-06-18","capabilities":{}}`,
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"version":"1"}}`,
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"a"}}`,
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":" ","version":"1"}}`,
	} {
		resp, ok := handleInitialize(json.RawMessage(`1`), "v", json.RawMessage(params), true)
		if ok || resp.Error == nil || resp.Error.Code != -32602 {
			t.Errorf("%s accepted: %+v", params, resp)
		}
	}
}

func TestOnlyBatchlessProtocolVersionsAreOffered(t *testing.T) {
	for asked, want := range map[string]string{"2025-06-18": "2025-06-18", "2024-11-05": "2024-11-05", "2025-03-26": "2025-06-18", "2099-01-01": "2025-06-18"} {
		resp, ok := handleInitialize(json.RawMessage(`1`), "v", json.RawMessage(initParamsJSON(asked)), true)
		result, _ := resp.Result.(map[string]any)
		if !ok || result["protocolVersion"] != want {
			t.Errorf("%s: %+v, want %s", asked, resp, want)
		}
	}
}

func TestReservedEnvelopeKeyVariants(t *testing.T) {
	for _, key := range []string{"Result", "re\u017fult", "METHOD", "Error", "result"} {
		frame := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,%q:1}`, key)
		if _, code, err := validateAndExtractMCPFrame(context.Background(), []byte(frame)); err == nil || code != -32600 {
			t.Errorf("key %q: code %d, err %v", key, code, err)
		}
	}
	if _, _, err := validateAndExtractMCPFrame(context.Background(), []byte(`{"jsonrpc":"2.0","method":"ping","extra":1}`)); err != nil {
		t.Errorf("extension member rejected: %v", err)
	}
}

func TestOutboundFrameCapExcludesNewline(t *testing.T) {
	ping := `{"jsonrpc":"2.0","id":7,"method":"ping"}`
	want := `{"jsonrpc":"2.0","id":7,"result":{}}`
	for _, tt := range []struct {
		limit int
		fits  bool
	}{{len(want), true}, {len(want) - 1, false}} {
		opts := defaultServeOptions()
		opts.maxResponseBytes = tt.limit
		var out strings.Builder
		_ = serveStdio(context.Background(), newMock(t).clients(), "v", strings.NewReader(ping+"\n"), &out, opts)
		if (out.String() == want+"\n") != tt.fits {
			t.Errorf("limit %d: output %q", tt.limit, out.String())
		}
	}
}

// slowWriter drains steadily but takes longer than one progress window per frame.
type slowWriter struct {
	delay time.Duration
	total int
}

func (w *slowWriter) Write(p []byte) (int, error) {
	time.Sleep(w.delay)
	w.total += len(p)
	return len(p), nil
}

func TestSteadySlowReaderIsNotCutOff(t *testing.T) {
	m := newMock(t)
	m.SetRecords(portaltest.Agreements, bigRecords(180, 8_000)...)
	opts := defaultServeOptions()
	opts.writeProgressTimeout = 250 * time.Millisecond
	out := &slowWriter{delay: 20 * time.Millisecond}
	in := strings.Join(append(handshakeLines(), agreementsCall), "\n") + "\n"
	if err := serveStdio(context.Background(), m.clients(), "v", strings.NewReader(in), out, opts); err != nil || out.total < 1<<20 {
		t.Fatalf("steady reader cut off after %d bytes: %v", out.total, err)
	}
}

func TestBlockedStdoutEndsTheServer(t *testing.T) {
	opts := defaultServeOptions()
	opts.writeProgressTimeout = 50 * time.Millisecond
	r, w := io.Pipe() // nobody reads
	defer r.Close()
	done := make(chan error, 1)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n")
	go func() { done <- serveStdio(context.Background(), newMock(t).clients(), "v", in, w, opts) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("blocked stdout reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server hangs on a blocked stdout")
	}
}

func TestEOFDrainCoversToolTimeout(t *testing.T) {
	if opts := defaultServeOptions(); opts.eofDrainTimeout <= opts.toolTimeout {
		t.Fatalf("EOF drain %v does not cover the tool timeout %v", opts.eofDrainTimeout, opts.toolTimeout)
	}
}
