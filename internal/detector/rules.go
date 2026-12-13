package detector

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/olgasafonova/ridge/internal/model"
)

// RulesConfig holds custom architecture validation rules loaded from .arch-rules.yaml.
type RulesConfig struct {
	Rules []Rule `yaml:"rules"`
}

// Rule defines a single architecture constraint.
type Rule struct {
	Name        string  `yaml:"name"`
	Description string  `yaml:"description"`
	Type        string  `yaml:"type"`     // "no_dependency" or "require_dependency"
	Severity    string  `yaml:"severity"` // "critical", "high", "medium", "low"
	From        Matcher `yaml:"from"`
	To          Matcher `yaml:"to"`
}

// Matcher filters nodes by type and/or path glob.
type Matcher struct {
	Type string `yaml:"type,omitempty"` // node type (endpoint, database, service, module, etc.)
	Path string `yaml:"path,omitempty"` // glob pattern on relative node path
}

// LoadRules reads and parses an .arch-rules.yaml file.
func LoadRules(path string) (*RulesConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading rules file: %w", err)
	}
	var cfg RulesConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing rules file: %w", err)
	}
	for i, r := range cfg.Rules {
		if r.Name == "" {
			return nil, fmt.Errorf("rule %d: name is required", i)
		}
		if r.Type != "no_dependency" && r.Type != "require_dependency" {
			return nil, fmt.Errorf("rule %q: type must be no_dependency or require_dependency", r.Name)
		}
	}
	return &cfg, nil
}

// CheckCustomRules evaluates custom rules against the graph.
func CheckCustomRules(graph *model.ArchGraph, rules *RulesConfig, rootPath string) []Violation {
	scope := ruleScope{graph: graph, root: rootPath}
	var violations []Violation
	for _, rule := range rules.Rules {
		switch rule.Type {
		case "no_dependency":
			violations = append(violations, scope.noDependency(rule)...)
		case "require_dependency":
			violations = append(violations, scope.requireDependency(rule)...)
		}
	}
	return violations
}

// ruleScope is the graph custom rules run against and the scan root that
// matcher path globs are relative to.
type ruleScope struct {
	graph *model.ArchGraph
	root  string
}

func (rs ruleScope) noDependency(rule Rule) []Violation {
	var violations []Violation
	for _, e := range rs.graph.Edges() {
		sourceNode := rs.graph.GetNode(e.Source)
		targetNode := rs.graph.GetNode(e.Target)
		if sourceNode == nil || targetNode == nil {
			continue
		}
		if rs.matches(sourceNode, rule.From) && rs.matches(targetNode, rule.To) {
			violations = append(violations, Violation{
				Rule:     rule.Name,
				Severity: rule.severity(),
				Subject:  fmt.Sprintf("%s -> %s", sourceNode.Name, targetNode.Name),
				Detail:   rule.detail(sourceNode, targetNode),
			})
		}
	}
	return violations
}

func (rs ruleScope) requireDependency(rule Rule) []Violation {
	sources := rs.matching(rule.From)
	if len(sources) == 0 {
		return nil
	}

	var violations []Violation
	for _, src := range sources {
		if rs.hasMatchingDependency(src, rule.To) {
			continue
		}
		violations = append(violations, Violation{
			Rule:     rule.Name,
			Severity: rule.severity(),
			Subject:  src.Name,
			Detail:   fmt.Sprintf("%s: %s %q has no dependency matching target criteria", rule.Name, src.Type, src.Name),
		})
	}
	return violations
}

// matching returns every node that satisfies matcher.
func (rs ruleScope) matching(matcher Matcher) []*model.Node {
	var out []*model.Node
	for _, n := range rs.graph.Nodes() {
		if rs.matches(n, matcher) {
			out = append(out, n)
		}
	}
	return out
}

// hasMatchingDependency reports whether src has at least one outgoing edge
// pointing to a node that satisfies matcher.
func (rs ruleScope) hasMatchingDependency(src *model.Node, matcher Matcher) bool {
	for _, e := range rs.graph.EdgesFrom(src.ID) {
		target := rs.graph.GetNode(e.Target)
		if target != nil && rs.matches(target, matcher) {
			return true
		}
	}
	return false
}

func (rs ruleScope) matches(node *model.Node, matcher Matcher) bool {
	if matcher.Type == "" && matcher.Path == "" {
		return false
	}
	if matcher.Type != "" && string(node.Type) != matcher.Type {
		return false
	}
	if matcher.Path != "" && !matcher.matchesPath(relativizePath(node.Path, rs.root)) {
		return false
	}
	return true
}

// matchesPath checks whether rel, a node path relative to the scan root,
// matches the Path glob either directly or with the directory portion (which
// lets a directory glob like "internal/foo" match files inside it).
func (m Matcher) matchesPath(rel string) bool {
	if matched, _ := filepath.Match(m.Path, rel); matched {
		return true
	}
	matched, _ := filepath.Match(m.Path, filepath.Dir(rel))
	return matched
}

// relativizePath strips rootPath (and the following separator) from p when
// p sits underneath it. Otherwise p is returned unchanged.
func relativizePath(p, rootPath string) string {
	if rootPath == "" || !strings.HasPrefix(p, rootPath) {
		return p
	}
	return strings.TrimPrefix(strings.TrimPrefix(p, rootPath), string(filepath.Separator))
}

// severity parses the rule's Severity, case-insensitively, defaulting to medium.
func (r Rule) severity() model.DiffSeverity {
	switch strings.ToLower(r.Severity) {
	case "critical":
		return model.SeverityCritical
	case "high":
		return model.SeverityHigh
	case "medium":
		return model.SeverityMedium
	case "low":
		return model.SeverityLow
	default:
		return model.SeverityMedium
	}
}

func (r Rule) detail(source, target *model.Node) string {
	if r.Description != "" {
		return fmt.Sprintf("%s: %s (%s) -> %s (%s)", r.Description, source.Name, source.Type, target.Name, target.Type)
	}
	return fmt.Sprintf("%s: %s (%s) -> %s (%s)", r.Name, source.Name, source.Type, target.Name, target.Type)
}
