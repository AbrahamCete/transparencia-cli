package portal

import (
	"fmt"

	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

// Pagination and text bounds shared by the CLI and the MCP schemas.
const (
	DefaultLimit   = 50
	MaxLimit       = 500
	MaxOffset      = 100_000
	MaxQueryLength = 100
	MinYear        = 2000
	MaxYear        = 2100
)

// Validate checks a query before any network I/O.
func (q Query) Validate() error {
	switch {
	case q.Limit < 1 || q.Limit > MaxLimit:
		return &ValidationError{Message: fmt.Sprintf("limit must be between 1 and %d", MaxLimit)}
	case q.Offset < 0 || q.Offset > MaxOffset:
		return &ValidationError{Message: fmt.Sprintf("offset must be between 0 and %d", MaxOffset)}
	case q.Year != 0 && (q.Year < MinYear || q.Year > MaxYear):
		return &ValidationError{Message: fmt.Sprintf("year must be between %d and %d", MinYear, MaxYear)}
	}
	for _, f := range []struct{ name, text string }{{"ministry", q.Ministry}, {"query", q.Text}, {"company", q.Company}} {
		if f.text == "" {
			continue
		}
		switch {
		case safe.HasInvalidInput(f.text):
			return &ValidationError{Message: f.name + " contains invalid UTF-8, control, or BiDi characters"}
		case foldText(f.text) == "":
			return &ValidationError{Message: f.name + " must contain letters or digits"}
		case len([]rune(f.text)) > MaxQueryLength:
			return &ValidationError{Message: fmt.Sprintf("%s exceeds %d characters", f.name, MaxQueryLength)}
		}
	}
	return nil
}
