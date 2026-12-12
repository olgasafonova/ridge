package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// validateRepo writes a minimal Go module plus extra files and runs
// arch_validate on it.
func validateRepo(t *testing.T, extra map[string]string) *ArchValidateResult {
	t.Helper()
	repo := t.TempDir()
	writeTestFile(t, repo, "go.mod", "module example.com/app\n\ngo 1.22\n")
	writeTestFile(t, repo, "cmd/api/main.go", "package main\n\nfunc main() {}\n")
	for name, content := range extra {
		writeTestFile(t, repo, name, content)
	}
	res, err := NewHandlerRegistry(testLogger()).archValidate(context.Background(), ArchValidateArgs{Path: repo})
	if err != nil {
		t.Fatalf("archValidate failed: %v", err)
	}
	return res
}

// A tsconfig that does not parse leaves valid unchanged, but the result must
// list the check that did not run and say so in the summary.
func TestArchValidate_ReportsUncheckedConfig(t *testing.T) {
	res := validateRepo(t, map[string]string{"web/tsconfig.json": `{"compilerOptions": `})

	if len(res.Unchecked) != 1 || !strings.Contains(res.Unchecked[0], "web/tsconfig.json") {
		t.Fatalf("unchecked = %v; want the broken tsconfig named", res.Unchecked)
	}
	if !strings.Contains(res.Summary, "1 check did not run") {
		t.Errorf("summary must scope the result, got %q", res.Summary)
	}
}

// An in-repo rules file that the opt-in keeps out is reported, not dropped.
func TestArchValidate_ReportsIgnoredRulesFile(t *testing.T) {
	t.Setenv(inRepoRulesEnv, "")
	res := validateRepo(t, map[string]string{".arch-rules.yaml": validRulesYAML})

	if len(res.Unchecked) != 1 || !strings.HasPrefix(res.Unchecked[0], "custom_rules: .arch-rules.yaml:") {
		t.Errorf("unchecked = %v; want the ignored rules file", res.Unchecked)
	}
}

// A clean repo carries coverage and adds nothing to the summary.
func TestArchValidate_CleanRepoHasCoverageAndNoScopeNote(t *testing.T) {
	res := validateRepo(t, nil)

	if len(res.Unchecked) != 0 {
		t.Errorf("want nothing unchecked, got %v", res.Unchecked)
	}
	if res.Coverage == nil || res.Coverage.FilesAnalyzed == 0 {
		t.Errorf("want coverage with analyzed files, got %+v", res.Coverage)
	}
	if strings.Contains(res.Summary, "did not run") || strings.Contains(res.Summary, "incomplete") {
		t.Errorf("clean summary gained a scope note: %q", res.Summary)
	}
}

// A scan that missed files says so: violations in those files are absent.
func TestAddValidationScope_IncompleteScan(t *testing.T) {
	res := &ArchValidateResult{Summary: "Validation complete: 0 violations found"}
	addValidationScope(res, nil, model.ScanCoverage{Recorded: true, FilesFailed: 2, Truncated: true})

	want := "The scan was incomplete (2 files failed to parse; a scan limit was hit)"
	if !strings.Contains(res.Summary, want) {
		t.Errorf("summary = %q; want it to contain %q", res.Summary, want)
	}
}
