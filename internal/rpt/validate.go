package rpt

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/AbrahamCete/transparencia-cli/internal/safe"
)

// Bounds shared by the CLI and the MCP schemas.
const (
	DefaultLimit   = 20
	MaxLimit       = 500
	MaxLevel       = 30
	MaxQueryLength = 100
)

// Patterns shared by validation and the MCP schemas.
const (
	PostCodePattern = `^[0-9]{1,8}$`
	GroupPattern    = `^[A-Za-z0-9]{1,4}$`
)

var (
	postCodeRe     = regexp.MustCompile(PostCodePattern)
	groupRe        = regexp.MustCompile(GroupPattern)
	ministryCodeRe = regexp.MustCompile(`^[0-9]{1,6}$`)
)

func validateEnum(name, value string, allowed []string) error {
	if value != "" && !slices.Contains(allowed, value) {
		return &ValidationError{Message: fmt.Sprintf("%s must be one of: %s", name, strings.Join(allowed, ", "))}
	}
	return nil
}

func validateRange(name string, n, hi int) error {
	if n < 1 || n > hi {
		return &ValidationError{Message: fmt.Sprintf("%s must be between 1 and %d", name, hi)}
	}
	return nil
}

func validateText(name, s string) error {
	switch {
	case safe.HasInvalidInput(s):
		return &ValidationError{Message: name + " contains invalid UTF-8, control, or BiDi characters"}
	case foldText(s) == "":
		return &ValidationError{Message: name + " must contain letters or digits"}
	case len([]rune(s)) > MaxQueryLength:
		return &ValidationError{Message: fmt.Sprintf("%s exceeds %d characters", name, MaxQueryLength)}
	}
	return nil
}

func validateMinistry(s string) error {
	if s == "" {
		return nil
	}
	if err := validateText("ministry", s); err != nil {
		return err
	}
	if ministryCodeRe.MatchString(strings.TrimSpace(s)) {
		return nil
	}
	if len(significantWords(s)) == 0 {
		return &ValidationError{Message: "ministry must be a code such as 50244, an acronym such as MAPA, or a distinctive part of a name"}
	}
	_, err := findBody(s)
	return err
}

func validateProvince(s string) error {
	if s == "" {
		return nil
	}
	if err := validateText("province", s); err != nil {
		return err
	}
	if _, ok := findProvince(s); !ok {
		return &ValidationError{Message: "province is not a known Spanish province or code (for example: Madrid, 28, A Coruña, or Extranjero for posts abroad)"}
	}
	return nil
}

func validatePostCode(s string) error {
	if !postCodeRe.MatchString(s) {
		return &ValidationError{Message: "code must be a numeric post code of up to 8 digits, such as 5448674"}
	}
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the query before any network I/O.
func (q SearchQuery) Validate() error {
	if q.Level != 0 {
		if err := validateRange("level", q.Level, MaxLevel); err != nil {
			return err
		}
		if q.Kind == KindPL {
			return &ValidationError{Message: "level only exists for civil servant posts (pf); labour posts have a professional group instead"}
		}
	}
	if q.Group != "" && !groupRe.MatchString(q.Group) {
		return &ValidationError{Message: "group must be a published value such as A1, C1C2, or M1"}
	}
	if q.Query != "" {
		if err := validateText("query", q.Query); err != nil {
			return err
		}
	}
	return firstError(
		validateEnum("kind", q.Kind, Kinds),
		validateEnum("status", q.Status, Statuses),
		validateRange("limit", q.Limit, MaxLimit),
		validateProvince(q.Province),
		validateMinistry(q.Ministry),
	)
}

// Validate checks the query before any network I/O.
func (q PostQuery) Validate() error {
	return firstError(validatePostCode(q.Code), validateEnum("kind", q.Kind, Kinds), validateMinistry(q.Ministry))
}

// Validate checks the query before any network I/O.
func (q VacancyQuery) Validate() error {
	return firstError(validateEnum("kind", q.Kind, Kinds), validateProvince(q.Province), validateMinistry(q.Ministry))
}

// Validate checks the query before any network I/O.
func (q KeysQuery) Validate() error {
	if q.Code != "" {
		switch {
		case safe.HasInvalidInput(q.Code) || strings.TrimSpace(q.Code) == "":
			return &ValidationError{Message: "code must be visible text without control or BiDi characters"}
		case len([]rune(q.Code)) > MaxQueryLength:
			return &ValidationError{Message: fmt.Sprintf("code exceeds %d characters", MaxQueryLength)}
		}
	}
	return firstError(validateEnum("kind", q.Kind, Kinds), validateMinistry(q.Ministry))
}

func validateStats(by, kind string) error {
	if by == "" {
		return &ValidationError{Message: "by is required: " + strings.Join(StatsDimensions, ", ")}
	}
	if by == "level" && kind == KindPL {
		return &ValidationError{Message: "level only exists for civil servant posts (pf); use group for labour posts"}
	}
	return firstError(validateEnum("by", by, StatsDimensions), validateEnum("kind", kind, Kinds))
}
