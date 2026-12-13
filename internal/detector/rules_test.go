package detector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// pathGraph has an API handler under /repo depending on a store file under
// /repo and on a vendored file outside it.
func pathGraph() *model.ArchGraph {
	g := model.NewGraph("/repo")
	g.AddNode(&model.Node{ID: "f:handler", Name: "handler", Type: model.NodeService, Path: "/repo/internal/api/handler.go"})
	g.AddNode(&model.Node{ID: "f:db", Name: "db", Type: model.NodeDatabase, Path: "/repo/internal/store/db.go"})
	g.AddNode(&model.Node{ID: "f:ext", Name: "ext", Type: model.NodeModule, Path: "/elsewhere/ext.go"})
	g.AddEdge(&model.Edge{Source: "f:handler", Target: "f:db", Type: model.EdgeDependency})
	g.AddEdge(&model.Edge{Source: "f:handler", Target: "f:ext", Type: model.EdgeDependency})
	return g
}

func TestCheckCustomRules_PathGlobs(t *testing.T) {
	tests := []struct {
		name     string
		from, to Matcher
		root     string
		want     []string // violation subjects
	}{
		{"directory glob to file glob", Matcher{Path: "internal/api"}, Matcher{Path: "internal/store/*.go"}, "/repo", []string{"handler -> db"}},
		{"glob that matches nothing", Matcher{Path: "internal/web"}, Matcher{Path: "internal/store/*.go"}, "/repo", nil},
		{"path outside the root stays absolute", Matcher{Path: "internal/api"}, Matcher{Path: "/elsewhere/*.go"}, "/repo", []string{"handler -> ext"}},
		{"empty root leaves paths absolute", Matcher{Path: "/repo/internal/api"}, Matcher{Path: "/repo/internal/store/*"}, "", []string{"handler -> db"}},
		{"type and path together", Matcher{Type: "service", Path: "internal/*"}, Matcher{Type: "database"}, "/repo", []string{"handler -> db"}},
		{"type that does not match", Matcher{Type: "database", Path: "internal/api"}, Matcher{Type: "database"}, "/repo", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rules := &RulesConfig{Rules: []Rule{{Name: "r", Type: "no_dependency", From: tt.from, To: tt.to}}}
			var got []string
			for _, v := range CheckCustomRules(pathGraph(), rules, tt.root) {
				got = append(got, v.Subject)
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("subjects = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckCustomRules_SeverityAndDetail(t *testing.T) {
	tests := []struct {
		severity, description string
		wantSeverity          model.DiffSeverity
		wantDetail            string
	}{
		{"critical", "", model.SeverityCritical, "r: api (service) -> main (database)"},
		{"HIGH", "", model.SeverityHigh, "r: api (service) -> main (database)"},
		{"medium", "", model.SeverityMedium, "r: api (service) -> main (database)"},
		{"Low", "keep api off the db", model.SeverityLow, "keep api off the db: api (service) -> main (database)"},
		{"", "", model.SeverityMedium, "r: api (service) -> main (database)"},
		{"urgent", "", model.SeverityMedium, "r: api (service) -> main (database)"},
	}
	for _, tt := range tests {
		t.Run(tt.severity, func(t *testing.T) {
			rules := &RulesConfig{Rules: []Rule{{
				Name: "r", Type: "no_dependency", Severity: tt.severity, Description: tt.description,
				From: service, To: database,
			}}}
			got := CheckCustomRules(ruleGraph(), rules, "/repo")
			if len(got) != 1 {
				t.Fatalf("want 1 violation, got %+v", got)
			}
			if got[0].Severity != tt.wantSeverity || got[0].Detail != tt.wantDetail {
				t.Errorf("got (%s, %q), want (%s, %q)", got[0].Severity, got[0].Detail, tt.wantSeverity, tt.wantDetail)
			}
		})
	}
}

// writeRules writes content as a rules file in a temp dir and returns its path.
func writeRules(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".arch-rules.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadRules_Valid(t *testing.T) {
	cfg, err := LoadRules(writeRules(t, "rules:\n  - name: no-db\n    type: no_dependency\n    from: {type: service}\n    to: {type: database}\n"))
	if err != nil {
		t.Fatalf("LoadRules: %v", err)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].To.Type != "database" {
		t.Errorf("LoadRules = %+v", cfg)
	}
}

func TestLoadRules_Errors(t *testing.T) {
	tests := []struct {
		name, path, wantErr string
	}{
		{"unparsable", writeRules(t, "rules: ["), "parsing rules file"},
		{"missing name", writeRules(t, "rules:\n  - type: no_dependency\n"), "rule 0: name is required"},
		{"unknown type", writeRules(t, "rules:\n  - name: x\n    type: maybe\n"), `rule "x": type must be`},
		{"missing file", filepath.Join(t.TempDir(), "absent.yaml"), "reading rules file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := LoadRules(tt.path); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
