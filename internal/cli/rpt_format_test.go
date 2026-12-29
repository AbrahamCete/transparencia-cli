package cli

import (
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/rpt"
)

// An unterminated escape sequence in one field must not swallow the fields after it.
func TestHumanFieldsAreSanitizedSeparately(t *testing.T) {
	for _, esc := range []string{"\x1b[", "\x1b]", "\x1b"} {
		var h humanWriter
		h.line("%s | %d | %s", "a"+esc, 7, "b\u202e")
		if got := h.buf.String(); got != "a | 7 | b\n" {
			t.Errorf("line with %q = %q", esc, got)
		}

		bad := func(s string) *string { s += esc; return &s }
		h = humanWriter{}
		renderRPTSearch(&h, &rpt.SearchResult{Posts: []rpt.Post{{
			Code: "1" + esc, Kind: rpt.KindPL, Title: bad("title"), Status: rpt.StatusVacant,
			Ministry: rpt.Ref{Code: "2", Name: bad("ministry")},
			Unit:     &rpt.Ref{Code: "3" + esc, Name: bad("unit")},
			Location: rpt.Place{Locality: &rpt.Ref{Name: bad("town")}, Province: &rpt.Ref{Name: bad("province")}},
			Labour:   &rpt.LabourTerms{Group: bad("group"), Specialty: bad("specialty")},
		}}})
		h.groups([]rpt.Group{{Key: bad("key"), Name: bad("name")}})
		for _, want := range []string{
			"  1 [pl] title | V (marked vacant; not an open job offer)\n",
			"      ministry | 3 unit | town, province\n",
			"      professional group group | specialty specialty\n",
			"  key name: 0 posts, 0 marked V, 0 NV\n",
		} {
			if !strings.Contains(h.buf.String(), want) {
				t.Errorf("with %q, %q is missing in:\n%s", esc, want, h.buf.String())
			}
		}
	}
}
