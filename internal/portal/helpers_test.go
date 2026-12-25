package portal

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/portaltest"
)

var bg = context.Background()

func newTestClient(t *testing.T) (*Client, *portaltest.Server) {
	t.Helper()
	srv := portaltest.New(t)
	return NewClient(WithBaseURL(srv.URL), WithRetryDelay(0)), srv
}

func codes(ws []Warning) map[string]bool {
	out := map[string]bool{}
	for _, w := range ws {
		out[w.Code] = true
	}
	return out
}

func isValidation(err error) bool { var e *ValidationError; return errors.As(err, &e) }
func isNotFound(err error) bool   { var e *NotFoundError; return errors.As(err, &e) }
func ptr[T any](v T) *T           { return &v }

func dumpJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
