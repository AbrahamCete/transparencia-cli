//go:build unix

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// Bounds on the resident memory of the real binary while it reads both national workbooks,
// whose sheets expand to 374 MB. They follow the memory targets of main.
const (
	maxCommandRSS = commandMemoryTarget + 20<<20
	maxServerRSS  = serverMemoryTarget + 20<<20
)

func peakRSS(t *testing.T, cmd *exec.Cmd) int64 {
	t.Helper()
	usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	if !ok {
		t.Fatal("no resource usage")
	}
	if runtime.GOOS == "darwin" {
		return int64(usage.Maxrss)
	}
	return int64(usage.Maxrss) << 10
}

func TestLiveMemoryIsBounded(t *testing.T) {
	if os.Getenv("TRANSPARENCIA_LIVE") != "1" {
		t.Skip("set TRANSPARENCIA_LIVE=1 to use the Transparency Portal")
	}
	bin := buildTestBinary(t)

	t.Run("command", func(t *testing.T) {
		t.Parallel()
		cmd := exec.Command(bin, "rpt", "vacancies")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res struct{ Total struct{ Posts int } }
		if err := json.Unmarshal(out, &res); err != nil || res.Total.Posts < 200_000 {
			t.Fatalf("posts = %d, %v", res.Total.Posts, err)
		}
		if rss := peakRSS(t, cmd); rss > maxCommandRSS {
			t.Errorf("peak memory = %d MB", rss>>20)
		} else {
			t.Logf("peak memory = %d MB for %d posts", rss>>20, res.Total.Posts)
		}
	})

	// Four calls at once: national scans must wait for each other.
	t.Run("MCP server", func(t *testing.T) {
		t.Parallel()
		in := []string{
			`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"live","version":"1"}}}`,
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		}
		for i, call := range []string{
			`"transparencia_rpt_vacancy_summary","arguments":{}`, `"transparencia_rpt_get_post","arguments":{"code":"5448674"}`,
			`"transparencia_rpt_search_posts","arguments":{"status":"V","limit":500}`, `"transparencia_rpt_vacancy_summary","arguments":{"ministry":"MAPA"}`,
		} {
			in = append(in, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%s}}`, i+1, call))
		}
		cmd := exec.Command(bin, "mcp")
		cmd.Stdin = strings.NewReader(strings.Join(in, "\n") + "\n")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		good := 0
		lines := bufio.NewScanner(strings.NewReader(string(out)))
		lines.Buffer(nil, 4<<20)
		for lines.Scan() {
			if strings.Contains(lines.Text(), `"content"`) && !strings.Contains(lines.Text(), `"isError":true`) {
				good++
			}
		}
		if good != 4 {
			t.Errorf("%d of 4 calls succeeded: %.2000s", good, out)
		}
		if rss := peakRSS(t, cmd); rss > maxServerRSS {
			t.Errorf("peak memory = %d MB", rss>>20)
		} else {
			t.Logf("peak memory = %d MB", rss>>20)
		}
	})
}
