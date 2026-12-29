package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
)

func TestRPTToolsReturnDataWithAttribution(t *testing.T) {
	c := newMock(t).clients()
	for _, tt := range []struct {
		name, args, key string
		want            any
	}{
		{"transparencia_rpt_search_posts", `{"ministry":"MAPA","status":"V","limit":1}`, "returned", 1.0},
		{"transparencia_rpt_search_posts", `{"kind":"pf","level":26,"province":"08","group":"A1","query":"inspector"}`, "truncated", false},
		{"transparencia_rpt_get_post", `{"code":"5448674"}`, "error", nil},
		{"transparencia_rpt_get_post", `{"code":"4901697","kind":"pl","ministry":"50244"}`, "error", nil},
		{"transparencia_rpt_vacancy_summary", `{"ministry":"AEAT","kind":"pf","province":"Barcelona"}`, "error", nil},
		{"transparencia_rpt_explain_key", `{"code":"EX11","ministry":"MAPA","kind":"pf"}`, "error", nil},
	} {
		out, isErr := callTool(t, c, tt.name, tt.args)
		if isErr || out[tt.key] != tt.want {
			t.Errorf("%s %s: %s = %v, want %v", tt.name, tt.args, tt.key, out[tt.key], tt.want)
			continue
		}
		src := out["sources"].([]any)[0].(map[string]any)
		if src["attribution"] != rpt.AttributionText || src["legal_notice"] != rpt.LegalNoticeURL || src["snapshot_date"] != "2026-10-01" {
			t.Errorf("%s: source = %v", tt.name, src)
		}
		if first := out["warnings"].([]any)[0].(map[string]any); first["code"] != "vacancy_status_not_legal" {
			t.Errorf("%s: warnings = %v", tt.name, out["warnings"])
		}
	}
}

func TestAnnotationsAreExplicitBooleans(t *testing.T) {
	raw, err := json.Marshal(listTools())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), `"annotations":{"readOnlyHint":true,"destructiveHint":false,"idempotentHint":true,"openWorldHint":true}`); n != 8 {
		t.Errorf("%d of 8 tools have the annotations: %s", n, raw)
	}
}

func TestRPTToolErrors(t *testing.T) {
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
			m.rpt.Before = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(tt.status); return true }
			out, isErr := callTool(t, m.clients(), "transparencia_rpt_vacancy_summary", `{"ministry":"MAPA"}`)
			body, _ := out["error"].(map[string]any)
			if !isErr || body["code"] != tt.code || strings.Contains(fmt.Sprint(body), "127.0.0.1") {
				t.Fatalf("result = %v", out)
			}
		})
	}
}

func TestRPTUnknownPostIsAToolError(t *testing.T) {
	out, isErr := callTool(t, newMock(t).clients(), "transparencia_rpt_get_post", `{"code":"1"}`)
	if body, _ := out["error"].(map[string]any); !isErr || body["code"] != "not_found" {
		t.Fatalf("result = %v", out)
	}
}

func TestRPTDescriptionsWarnAboutVacancies(t *testing.T) {
	for _, tool := range rptTools() {
		if tool.Name != "transparencia_rpt_explain_key" && !strings.Contains(tool.Description, "Status V (vacante) is NOT an open job offer") {
			t.Errorf("%s does not explain status V", tool.Name)
		}
	}
}

// National scans run one at a time. The calls that wait for their turn must not delay calls
// with a ministry, calls of the active publicity tools, or calls that are invalid.
func TestNationalScansDoNotDelayOtherCalls(t *testing.T) {
	const nationals = maxConcurrentToolCalls + 2
	m := newMock(t)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	blocked := make(chan struct{}, nationals)
	m.rpt.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.Path, "/total/") {
			blocked <- struct{}{}
			select {
			case <-gate:
			case <-r.Context().Done():
			}
		}
		return false
	}
	inR, inW := io.Pipe()
	outW := &chanWriter{ch: make(chan []byte, 64)}
	done := make(chan error, 1)
	go func() {
		done <- serveStdio(context.Background(), m.clients(), "0.1.0", inR, outW, defaultServeOptions())
	}()
	lines := handshakeLines()
	for i := range nationals {
		lines = append(lines, callLine(100+i, "transparencia_rpt_vacancy_summary", `{}`))
	}
	if _, err := io.WriteString(inW, strings.Join(lines, "\n")+"\n"); err != nil {
		t.Fatal(err)
	}
	readFrame(t, outW.ch, 5*time.Second) // initialize
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("no national scan started")
	}
	time.Sleep(50 * time.Millisecond) // let the other national calls start waiting

	for id, call := range map[int]struct {
		name, args string
		invalid    bool
	}{
		200: {"transparencia_rpt_search_posts", `{"limit":0}`, true},
		201: {"transparencia_rpt_search_posts", `{"status":"v"}`, true},
		202: {"transparencia_rpt_get_post", `{"code":"x"}`, true},
		203: {"transparencia_rpt_vacancy_summary", `{"ministry":"MAPA"}`, false},
		204: {"transparencia_rpt_explain_key", `{"code":"V","ministry":"MAPA"}`, false},
		205: {"transparencia_severance", `{}`, false},
		206: {"transparencia_agreements", `{"ministry":"igualdad"}`, false},
		207: {"transparencia_salaries", `{"year":1999}`, true},
	} {
		if _, err := io.WriteString(inW, callLine(id, call.name, call.args)+"\n"); err != nil {
			t.Fatal(err)
		}
		r := readFrame(t, outW.ch, 5*time.Second)
		if string(r.ID) != fmt.Sprint(id) || (r.Error != nil) != call.invalid {
			t.Errorf("%s %s: %+v", call.name, call.args, r)
		}
	}

	for id, method := range map[int]string{300: "ping", 301: "tools/list"} {
		if _, err := fmt.Fprintf(inW, `{"jsonrpc":"2.0","id":%d,"method":%q}`+"\n", id, method); err != nil {
			t.Fatal(err)
		}
		if r := readFrame(t, outW.ch, 5*time.Second); string(r.ID) != fmt.Sprint(id) || r.Error != nil {
			t.Errorf("%s: %+v", method, r)
		}
	}

	release()
	for range nationals {
		if r := readFrame(t, outW.ch, 10*time.Second); r.Error != nil || strings.Contains(string(r.Result), `"isError":true`) {
			t.Errorf("national call: %+v", r)
		}
	}
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// Invalid calls are answered even when no more calls can be queued.
func TestInvalidCallsNeedNoCapacity(t *testing.T) {
	m := newMock(t)
	_, release := m.block()
	defer release()
	inR, inW := io.Pipe()
	outW := &chanWriter{ch: make(chan []byte, 64)}
	done := make(chan error, 1)
	go func() {
		done <- serveStdio(context.Background(), m.clients(), "0.1.0", inR, outW, defaultServeOptions())
	}()
	lines := handshakeLines()
	for i := range maxInflightToolCalls {
		lines = append(lines, callLine(100+i, "transparencia_severance", `{}`))
	}
	lines = append(lines, callLine(200, "transparencia_rpt_search_posts", `{"limit":0}`), callLine(201, "transparencia_severance", `{"limit":0}`))
	if _, err := io.WriteString(inW, strings.Join(lines, "\n")+"\n"); err != nil {
		t.Fatal(err)
	}
	readFrame(t, outW.ch, 5*time.Second) // initialize
	for _, id := range []string{"200", "201"} {
		if r := readFrame(t, outW.ch, 5*time.Second); string(r.ID) != id || r.Error == nil || r.Error.Code != -32602 {
			t.Errorf("response = %+v", r)
		}
	}
	release()
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
