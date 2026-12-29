package rpt

import (
	"context"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/rpttest"
)

var ctx = context.Background()

func newTestClient(t *testing.T) (*Client, *rpttest.Server) {
	t.Helper()
	srv := rpttest.New(t)
	return NewClient(WithBaseURL(srv.URL), WithRetryDelay(0)), srv
}

func codes(ws []Warning) map[string]bool {
	out := map[string]bool{}
	for _, w := range ws {
		out[w.Code] = true
	}
	return out
}

func text(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}
