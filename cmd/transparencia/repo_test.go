package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AbrahamCete/transparencia-cli/internal/portal"
)

func readRepoFile(t *testing.T, parts ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// workflowStep returns the body of a named step, or "" when it is absent.
func workflowStep(workflow, name string) string {
	_, rest, _ := strings.Cut(workflow, "- name: "+name+"\n")
	body, _, _ := strings.Cut(rest, "\n\n")
	return strings.TrimSpace(body)
}

func TestReleaseVerifiesWhatCIVerifies(t *testing.T) {
	ci := readRepoFile(t, ".github", "workflows", "ci.yml")
	release := readRepoFile(t, ".github", "workflows", "release.yml")
	verify, publish, ok := strings.Cut(release, "\n  release:\n")
	if !ok || !strings.Contains(publish, "needs: verify") {
		t.Fatal("release job must depend on a separate verify job")
	}
	for _, step := range []string{"Test with race detector", "Compile Windows test binaries for all packages", "Cross-compile all release targets"} {
		if want := workflowStep(ci, step); want == "" || workflowStep(verify, step) != want {
			t.Errorf("verify job must run the CI step %q", step)
		}
	}
	for _, workflow := range []string{ci, release} {
		for _, line := range strings.Split(workflow, "\n") {
			_, ref, uses := strings.Cut(line, "uses: ")
			if !uses {
				continue
			}
			_, sha, _ := strings.Cut(strings.Fields(ref)[0], "@")
			if len(sha) != 40 {
				t.Errorf("action is not pinned to a commit: %s", ref)
			}
		}
	}
}

// The Windows step must reach every package, so it cannot name them one by one.
func TestWindowsStepCompilesEveryPackage(t *testing.T) {
	step := workflowStep(readRepoFile(t, ".github", "workflows", "ci.yml"), "Compile Windows test binaries for all packages")
	if !strings.Contains(step, "go list ./...") || !strings.Contains(step, "GOOS=windows") {
		t.Errorf("step = %s", step)
	}
}

func TestDocsCoverBothParts(t *testing.T) {
	for name, body := range map[string]string{
		"Spanish document": readRepoFile(t, "docs", "reforma-digital-README.md"), "README": readRepoFile(t, "README.md"),
	} {
		for _, want := range []string{
			"`salaries`", "`agreements`", "`revolving-door`", "`severance`",
			"`rpt search", "`rpt post", "`rpt vacancies", "`rpt stats", "`rpt keys", "`rpt info",
			"`transparencia_salaries`", "`transparencia_agreements`", "`transparencia_revolving_door`", "`transparencia_severance`",
			"`transparencia_rpt_search_posts`", "`transparencia_rpt_get_post`", "`transparencia_rpt_vacancy_summary`", "`transparencia_rpt_explain_key`",
			"truncated", "no se corresponde",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %s", name, want)
			}
		}
	}
}

func TestModuleAndDocs(t *testing.T) {
	mod := readRepoFile(t, "go.mod")
	if strings.Contains(mod, "require") || !strings.Contains(mod, "\ngo 1.24\n") {
		t.Errorf("go.mod = %s", mod)
	}
	doc := readRepoFile(t, "docs", "reforma-digital-README.md")
	if n := strings.Count(doc, "\n"); n < 45 || n > 58 {
		t.Errorf("Spanish document has %d lines, want 45 to 58", n)
	}
	for name, body := range map[string]string{"Spanish document": doc, "README": readRepoFile(t, "README.md")} {
		if !strings.Contains(body, portal.AttributionText) || !strings.Contains(body, portal.LegalNoticeURL) {
			t.Errorf("%s lacks the attribution", name)
		}
	}
}
