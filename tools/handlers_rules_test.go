package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/detector"
)

const validRulesYAML = `rules:
  - name: forbid-handler-touches-db
    type: no_dependency
    severity: high
    from:
      type: service
    to:
      type: database
`

// TestLoadCustomRules_RefusedByDefault verifies that an in-repo
// .arch-rules.yaml is ignored unless the opt-in env var is set.
// Threat model: an attacker who controls the analyzed content could
// otherwise ship rules that downgrade their own violations.
func TestLoadCustomRules_RefusedByDefault(t *testing.T) {
	repo := t.TempDir()
	rulesPath := filepath.Join(repo, ".arch-rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(validRulesYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(inRepoRulesEnv, "")

	h := NewHandlerRegistry(testLogger())
	rules, unchecked := h.loadCustomRules(repo)

	if rules != nil {
		t.Fatalf("expected nil rules when %s is unset, got %+v", inRepoRulesEnv, rules)
	}
	// The file's rules did not run, so a clean validation must say so.
	assertRulesNotRun(t, unchecked, inRepoRulesEnv)
}

// TestLoadCustomRules_LoadedWithOptIn verifies that the env var = "1"
// gates the load, and the parsed rules round-trip.
func TestLoadCustomRules_LoadedWithOptIn(t *testing.T) {
	repo := t.TempDir()
	rulesPath := filepath.Join(repo, ".arch-rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(validRulesYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(inRepoRulesEnv, "1")

	h := NewHandlerRegistry(testLogger())
	rules, unchecked := h.loadCustomRules(repo)

	if rules == nil {
		t.Fatal("expected rules to load when env=1, got nil")
	}
	if len(unchecked) != 0 {
		t.Errorf("loaded rules must not be reported unchecked, got %v", unchecked)
	}
	if len(rules.Rules) != 1 || rules.Rules[0].Name != "forbid-handler-touches-db" {
		t.Fatalf("unexpected parsed rules: %+v", rules.Rules)
	}
}

// TestLoadCustomRules_NoFile verifies that a missing rules file returns
// nil without warning, regardless of the env var.
func TestLoadCustomRules_NoFile(t *testing.T) {
	repo := t.TempDir()
	t.Setenv(inRepoRulesEnv, "1")

	h := NewHandlerRegistry(testLogger())
	rules, unchecked := h.loadCustomRules(repo)

	if rules != nil {
		t.Fatalf("expected nil rules when file absent, got %+v", rules)
	}
	if len(unchecked) != 0 {
		t.Errorf("no rules file means nothing to run, not unchecked; got %v", unchecked)
	}
}

// TestLoadCustomRules_ParseFailureIsUnchecked verifies that a rules file
// that fails to load is reported, not silently dropped.
func TestLoadCustomRules_ParseFailureIsUnchecked(t *testing.T) {
	repo := t.TempDir()
	bad := "rules:\n  - name: no-type\n"
	if err := os.WriteFile(filepath.Join(repo, ".arch-rules.yaml"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(inRepoRulesEnv, "1")

	rules, unchecked := NewHandlerRegistry(testLogger()).loadCustomRules(repo)
	if rules != nil {
		t.Fatalf("expected nil rules for an invalid file, got %+v", rules)
	}
	assertRulesNotRun(t, unchecked, "type must be")
}

// assertRulesNotRun checks for exactly one custom_rules unchecked entry whose
// reason contains want.
func assertRulesNotRun(t *testing.T, unchecked []detector.Unchecked, want string) {
	t.Helper()
	if len(unchecked) != 1 {
		t.Fatalf("want 1 unchecked entry, got %v", unchecked)
	}
	if unchecked[0].Check != "custom_rules" {
		t.Errorf("check = %q, want custom_rules", unchecked[0].Check)
	}
	if !strings.Contains(unchecked[0].Reason, want) {
		t.Errorf("reason %q lacks %q", unchecked[0].Reason, want)
	}
}

// TestLoadCustomRules_OptInRejectsNonOne verifies that values other than
// exactly "1" do not opt in (e.g., "true", "yes", "0" all stay refused).
func TestLoadCustomRules_OptInRejectsNonOne(t *testing.T) {
	repo := t.TempDir()
	rulesPath := filepath.Join(repo, ".arch-rules.yaml")
	if err := os.WriteFile(rulesPath, []byte(validRulesYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, v := range []string{"true", "yes", "0", "2", " 1"} {
		t.Run("env="+v, func(t *testing.T) {
			t.Setenv(inRepoRulesEnv, v)
			h := NewHandlerRegistry(testLogger())
			if got, _ := h.loadCustomRules(repo); got != nil {
				t.Fatalf("expected nil rules for env=%q, got %+v", v, got)
			}
		})
	}
}
