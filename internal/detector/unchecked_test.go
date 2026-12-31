package detector

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// environmentReport runs the environment check without a time limit.
func environmentReport(t *testing.T, repo string) ValidationReport {
	t.Helper()
	report, err := CheckEnvironmentReport(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// endsAfter is a context whose time is up after a number of looks at it.
type endsAfter struct {
	context.Context
	looks int
}

func (c *endsAfter) Err() error {
	if c.looks == 0 {
		return context.DeadlineExceeded
	}
	c.looks--
	return nil
}

// The walk looks at the time once per entry: the root, a, a/go.mod, and then b.
func TestCheckEnvironmentReport_KeepsWhatItFoundBeforeTheTimeWasUp(t *testing.T) {
	repo := t.TempDir()
	for _, dir := range []string{"a", "b"} {
		writeFile(t, repo, dir+"/go.mod", "module example.com/"+dir+"\n\nreplace example.com/x => ./missing\n")
	}

	report, err := CheckEnvironmentReport(&endsAfter{Context: t.Context(), looks: 3}, repo)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want the error of the context, got %v", err)
	}
	if len(report.Violations) != 1 || !strings.HasPrefix(report.Violations[0].Subject, "a/go.mod") {
		t.Errorf("want only the finding in a/go.mod, got %+v", report.Violations)
	}
}

// A tsconfig.json that does not parse is still not a violation, but its path
// checks did not run, and the report has to say so.
func TestCheckEnvironmentReport_UnparsableTSConfigIsUnchecked(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, repo, "web/tsconfig.json", `{"compilerOptions": {"baseUrl": `)

	report := environmentReport(t, repo)
	if len(report.Violations) != 0 {
		t.Errorf("a parse failure is not a violation, got %+v", report.Violations)
	}
	assertOneUnchecked(t, report.Unchecked, Unchecked{Check: "tsconfig_path_target_missing", Subject: "web/tsconfig.json", Reason: "could not parse"})
}

func TestCheckEnvironmentReport_UnreadableGoModIsUnchecked(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions cannot make a file unreadable here")
	}
	repo := t.TempDir()
	writeFile(t, repo, "go.mod", "module example.com/app\n")
	if err := os.Chmod(filepath.Join(repo, "go.mod"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(repo, "go.mod"), 0o644) })

	assertOneUnchecked(t, environmentReport(t, repo).Unchecked, Unchecked{Check: "go_mod_replace_target_missing", Subject: "go.mod", Reason: "could not read go.mod"})
}

// A parsable tsconfig with nothing wrong leaves nothing unchecked.
func TestCheckEnvironmentReport_CleanConfigHasNoUnchecked(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, repo, "tsconfig.json", `{"compilerOptions": {}}`)
	if got := environmentReport(t, repo).Unchecked; len(got) != 0 {
		t.Errorf("want nothing unchecked, got %v", got)
	}
}

// ruleGraph has one service depending on one database.
func ruleGraph() *model.ArchGraph {
	g := model.NewGraph("/repo")
	g.AddNode(&model.Node{ID: "svc:api", Name: "api", Type: model.NodeService})
	g.AddNode(&model.Node{ID: "db:main", Name: "main", Type: model.NodeDatabase})
	g.AddEdge(&model.Edge{Source: "svc:api", Target: "db:main", Type: model.EdgeDependency})
	return g
}

// Node-type matchers for the rule tests; the misspelled ones match nothing.
var (
	service  = Matcher{Type: "service"}
	database = Matcher{Type: "database"}
	queue    = Matcher{Type: "queue"}
	servce   = Matcher{Type: "servce"}
	databse  = Matcher{Type: "databse"}
)

// rule wraps one rule named "r" in a RulesConfig.
func rule(ruleType string, from, to Matcher) *RulesConfig {
	return &RulesConfig{Rules: []Rule{{Name: "r", Type: ruleType, From: from, To: to}}}
}

// A pattern typo used to pass silently: the rule matched nothing, so it
// found nothing. Each of these must now be reported unchecked.
func TestCheckCustomRulesReport_UnmatchedPatternsAreUnchecked(t *testing.T) {
	tests := []struct {
		name       string
		rules      *RulesConfig
		wantReason string
	}{
		{"no_dependency, from matches nothing", rule("no_dependency", servce, database), "from pattern matched no nodes"},
		{"no_dependency, to matches nothing", rule("no_dependency", service, databse), "to pattern matched no nodes"},
		{"require_dependency, from matches nothing", rule("require_dependency", servce, database), "from pattern matched no nodes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := CheckCustomRulesReport(ruleGraph(), tc.rules, "/repo")
			if len(report.Violations) != 0 {
				t.Errorf("an unmatched rule cannot violate, got %+v", report.Violations)
			}
			assertOneUnchecked(t, report.Unchecked, Unchecked{Check: "r", Reason: tc.wantReason})
		})
	}
}

// A require_dependency whose target matches nothing is still evaluated:
// every source then lacks the dependency, which is a real finding.
func TestCheckCustomRulesReport_RequireWithMissingTargetStillViolates(t *testing.T) {
	report := CheckCustomRulesReport(ruleGraph(), rule("require_dependency", service, queue), "/repo")
	if len(report.Unchecked) != 0 {
		t.Errorf("want the rule evaluated, got unchecked %v", report.Unchecked)
	}
	if len(report.Violations) != 1 {
		t.Errorf("want 1 violation (api has no queue dependency), got %+v", report.Violations)
	}
}

// A rule that matches and holds produces neither a violation nor an
// unchecked entry; one that matches and breaks produces a violation.
func TestCheckCustomRulesReport_MatchedRulesAreEvaluated(t *testing.T) {
	if got := CheckCustomRulesReport(ruleGraph(), rule("require_dependency", service, database), "/repo"); len(got.Violations)+len(got.Unchecked) != 0 {
		t.Errorf("satisfied rule: want nothing, got %+v", got)
	}
	if got := CheckCustomRulesReport(ruleGraph(), rule("no_dependency", service, database), "/repo"); len(got.Violations) != 1 {
		t.Errorf("broken rule: want 1 violation, got %+v", got)
	}
}

// assertOneUnchecked checks for exactly one entry matching want: the same
// check, the same subject when want sets one, and a reason containing
// want.Reason.
func assertOneUnchecked(t *testing.T, unchecked []Unchecked, want Unchecked) {
	t.Helper()
	if len(unchecked) != 1 {
		t.Fatalf("want 1 unchecked entry, got %v", unchecked)
	}
	got := unchecked[0]
	if got.Check != want.Check {
		t.Errorf("check = %q, want %q", got.Check, want.Check)
	}
	if want.Subject != "" && got.Subject != want.Subject {
		t.Errorf("subject = %q, want %q", got.Subject, want.Subject)
	}
	if !strings.Contains(got.Reason, want.Reason) {
		t.Errorf("reason %q lacks %q", got.Reason, want.Reason)
	}
}
