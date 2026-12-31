package detector

import (
	"fmt"

	"github.com/olgasafonova/ridge/internal/model"
)

// Unchecked names a check that could not run, so its zero violations prove
// nothing: a config file that would not parse, or a custom rule whose
// pattern matched no nodes. Reporting it keeps "no violations" scoped to the
// checks that actually ran.
type Unchecked struct {
	Check   string `json:"check"`
	Subject string `json:"subject"`
	Reason  string `json:"reason"`
}

// String renders the unchecked entry in the "check: subject: reason" shape
// used beside formatted violations.
func (u Unchecked) String() string {
	return fmt.Sprintf("%s: %s: %s", u.Check, u.Subject, u.Reason)
}

// ValidationReport pairs the violations found with the checks that could
// not run.
type ValidationReport struct {
	Violations []Violation
	Unchecked  []Unchecked
}

// Validate runs every built-in and custom check on the graph and reports both
// what it found and what it could not check. The report includes environment,
// the outcome of CheckEnvironmentReport: that check walks the file system, so
// the caller runs it, with its own time limit.
func Validate(graph *model.ArchGraph, customRules *RulesConfig, environment ValidationReport) ValidationReport {
	var report ValidationReport
	report.Violations = append(report.Violations, checkCycles(graph)...)
	report.Violations = append(report.Violations, checkOrphans(graph)...)
	report.Violations = append(report.Violations, checkLayeringViolations(graph)...)
	report.add(environment)
	if customRules != nil {
		report.add(CheckCustomRulesReport(graph, customRules, graph.RootPath))
	}
	return report
}

// add merges another report's findings into r.
func (r *ValidationReport) add(other ValidationReport) {
	r.Violations = append(r.Violations, other.Violations...)
	r.Unchecked = append(r.Unchecked, other.Unchecked...)
}

// unmatchedReason explains why a custom rule cannot be evaluated against this
// graph, or returns "" when it can. A rule whose from pattern matches nothing
// passes vacuously, as does a no_dependency rule whose to pattern matches
// nothing; a typo in either pattern would otherwise look like a clean pass.
// A require_dependency rule whose to matches nothing is still evaluated: every
// source then violates it, which is a real finding.
func (rs ruleScope) unmatchedReason(rule Rule) string {
	if len(rs.matching(rule.From)) == 0 {
		return "from pattern matched no nodes"
	}
	if rule.Type != "no_dependency" {
		return ""
	}
	if len(rs.matching(rule.To)) == 0 {
		return "to pattern matched no nodes"
	}
	return ""
}

// CheckCustomRulesReport evaluates custom rules and reports, as unchecked,
// each rule whose patterns leave nothing to evaluate. The rules that can run
// go to CheckCustomRules unchanged.
func CheckCustomRulesReport(graph *model.ArchGraph, rules *RulesConfig, rootPath string) ValidationReport {
	scope := ruleScope{graph: graph, root: rootPath}
	var report ValidationReport
	runnable := &RulesConfig{}
	for _, rule := range rules.Rules {
		if reason := scope.unmatchedReason(rule); reason != "" {
			report.Unchecked = append(report.Unchecked, Unchecked{Check: rule.Name, Subject: rule.Type, Reason: reason})
			continue
		}
		runnable.Rules = append(runnable.Rules, rule)
	}
	report.Violations = CheckCustomRules(graph, runnable, rootPath)
	return report
}
