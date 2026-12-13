package drift

import (
	"fmt"
	"sort"
	"strings"

	"github.com/olgasafonova/ridge/internal/model"
)

// Narrate produces a natural-language summary of a DiffReport. The output is
// 1 sentence for an empty diff and 2-5 sentences otherwise. No LLM calls;
// the function is deterministic templating built from the structured diff.
func Narrate(report *model.DiffReport) string {
	baseRef, headRef := refs(report)

	if report == nil || !report.HasChanges() {
		return fmt.Sprintf("No structural change between %s and %s.", baseRef, headRef)
	}

	groups := classifyDiff(report)

	sentences := []string{
		fmt.Sprintf("Between %s and %s, %s.", baseRef, headRef, groups.dominantMove()),
	}
	sentences = append(sentences, groups.nodeSentences()...)
	sentences = append(sentences, groups.edgeSentences()...)
	sentences = append(sentences, groups.closingSentences(report.MaxSeverity)...)

	return strings.Join(sentences, " ")
}

// refs returns the report's base and compare refs, falling back to
// "baseline" and "current" when the report or a ref is missing.
func refs(report *model.DiffReport) (base, head string) {
	base, head = "baseline", "current"
	if report == nil {
		return base, head
	}
	if report.BaseRef != "" {
		base = report.BaseRef
	}
	if report.CompareRef != "" {
		head = report.CompareRef
	}
	return base, head
}

// diffGroups buckets a DiffReport's entries by category and change kind so the
// narrative builders can speak in counts and slices instead of re-filtering.
type diffGroups struct {
	addedNodes   []model.DiffEntry
	removedNodes []model.DiffEntry
	addedEdges   []model.DiffEntry
	removedEdges []model.DiffEntry
	modified     []model.DiffEntry
	validations  []model.DiffEntry
}

func classifyDiff(report *model.DiffReport) diffGroups {
	added := report.ChangesByType(model.ChangeAdded)
	removed := report.ChangesByType(model.ChangeRemoved)
	return diffGroups{
		addedNodes:   filterCategory(added, "node"),
		removedNodes: filterCategory(removed, "node"),
		addedEdges:   filterCategory(added, "edge"),
		removedEdges: filterCategory(removed, "edge"),
		modified:     report.ChangesByType(model.ChangeModified),
		validations:  filterCategory(report.Changes, "validation"),
	}
}

func (g diffGroups) nodeSentences() []string {
	var sentences []string
	if len(g.addedNodes) > 0 {
		sentences = append(sentences, clause("added "+nodeChanges(g.addedNodes).summary()).sentence())
	}
	if len(g.removedNodes) > 0 {
		sentences = append(sentences, clause("removed "+nodeChanges(g.removedNodes).summary()).sentence())
	}
	return sentences
}

func (g diffGroups) edgeSentences() []string {
	if len(g.addedEdges) == 0 && len(g.removedEdges) == 0 {
		return nil
	}
	return []string{g.edgeChange().sentence()}
}

// closingSentences reports validation findings, or else a high overall
// severity, or else nothing.
func (g diffGroups) closingSentences(severity model.DiffSeverity) []string {
	if len(g.validations) > 0 {
		details := make([]string, 0, len(g.validations))
		for _, v := range g.validations {
			details = append(details, v.Detail)
		}
		return []string{"Validation: " + strings.Join(details, "; ") + "."}
	}
	if severity == model.SeverityHigh {
		return []string{"Overall severity: high."}
	}
	return nil
}

func (g diffGroups) edgeCount() int {
	return len(g.addedEdges) + len(g.removedEdges)
}

// dominantMove picks the highest-impact phrase to lead the paragraph with.
// Validation issues outrank node changes, which outrank edge changes.
func (g diffGroups) dominantMove() string {
	totalNodes := len(g.addedNodes) + len(g.removedNodes)
	totalEdges := g.edgeCount()

	switch {
	case totalNodes > 0:
		return strings.Join(g.nodeMoveParts(), ", ")
	case totalEdges > 0:
		return fmt.Sprintf("%d dependency %s changed", totalEdges, edgeNoun.forCount(totalEdges))
	case len(g.modified) > 0:
		return fmt.Sprintf("%d %s modified in place", len(g.modified), componentNoun.forCount(len(g.modified)))
	}
	return "structural changes detected"
}

// nodeMoveParts builds the comma-joined fragments for the leading sentence
// when nodes are the dominant change.
func (g diffGroups) nodeMoveParts() []string {
	parts := make([]string, 0, 4)
	if len(g.addedNodes) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s added", len(g.addedNodes), componentNoun.forCount(len(g.addedNodes))))
	}
	if len(g.removedNodes) > 0 {
		parts = append(parts, fmt.Sprintf("%d removed", len(g.removedNodes)))
	}
	if len(g.modified) > 0 {
		parts = append(parts, fmt.Sprintf("%d modified", len(g.modified)))
	}
	if totalEdges := g.edgeCount(); totalEdges > 0 {
		parts = append(parts, fmt.Sprintf("%d dependency %s changed", totalEdges, edgeNoun.forCount(totalEdges)))
	}
	return parts
}

func (g diffGroups) edgeChange() clause {
	added, removed := len(g.addedEdges), len(g.removedEdges)
	switch {
	case added > 0 && removed > 0:
		return clause(fmt.Sprintf("dependency edges shifted: %d added and %d removed", added, removed))
	case added > 0:
		return clause(fmt.Sprintf("added %d new dependency %s", added, edgeNoun.forCount(added)))
	case removed > 0:
		return clause(fmt.Sprintf("removed %d dependency %s", removed, edgeNoun.forCount(removed)))
	}
	return ""
}

// nodeChanges are the diff entries for nodes added, or for nodes removed.
type nodeChanges []model.DiffEntry

// summary builds a phrase like "2 packages (foo, bar) and 1 database (postgres)".
func (nc nodeChanges) summary() string {
	byType := map[string]nameList{}
	var typeOrder []string
	for _, e := range nc {
		typ, name := nodeTypeAndName(e.Subject)
		if _, ok := byType[typ]; !ok {
			typeOrder = append(typeOrder, typ)
		}
		byType[typ] = append(byType[typ], name)
	}
	sort.Strings(typeOrder)

	phrases := make(phraseList, 0, len(typeOrder))
	for _, typ := range typeOrder {
		names := byType[typ]
		sort.Strings(names)
		label := typeNoun(typ).forCount(len(names))
		phrases = append(phrases, fmt.Sprintf("%d %s (%s)", len(names), label, names.trimmed()))
	}
	return phrases.join()
}

// nodeTypeAndName splits a node ID like "pkg:internal/foo" into ("pkg", "internal/foo").
// IDs without a colon are treated as opaque names with type "node".
func nodeTypeAndName(subject string) (typ, name string) {
	if i := strings.Index(subject, ":"); i > 0 {
		return subject[:i], subject[i+1:]
	}
	return "node", subject
}

func filterCategory(entries []model.DiffEntry, category string) []model.DiffEntry {
	out := make([]model.DiffEntry, 0, len(entries))
	for _, e := range entries {
		if e.Category == category {
			out = append(out, e)
		}
	}
	return out
}

// maxNamesListed caps how many names a node phrase spells out.
const maxNamesListed = 3

// nameList is the sorted names of one node type within a node phrase.
type nameList []string

// trimmed joins the first maxNamesListed names and counts the rest.
func (names nameList) trimmed() string {
	if len(names) <= maxNamesListed {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:maxNamesListed], ", ") + fmt.Sprintf(", and %d more", len(names)-maxNamesListed)
}

// phraseList is the per-type phrases of one node sentence.
type phraseList []string

// join joins the phrases as an English list: "a", "a and b", "a, b, and c".
func (phrases phraseList) join() string {
	switch len(phrases) {
	case 0:
		return ""
	case 1:
		return phrases[0]
	case 2:
		return phrases[0] + " and " + phrases[1]
	}
	return strings.Join(phrases[:len(phrases)-1], ", ") + ", and " + phrases[len(phrases)-1]
}

// noun is a display noun as {singular, plural}.
type noun [2]string

// forCount returns the singular for exactly one, the plural otherwise.
func (nn noun) forCount(n int) string {
	if n == 1 {
		return nn[0]
	}
	return nn[1]
}

var (
	edgeNoun      = noun{"edge", "edges"}
	componentNoun = noun{"component", "components"}
)

// typeNouns maps a node-ID prefix to its display noun.
// Unknown prefixes fall back to {"node", "nodes"}.
var typeNouns = map[string]noun{
	"pkg":          {"package", "packages"},
	"svc":          {"service", "services"},
	"service":      {"service", "services"},
	"module":       {"module", "modules"},
	"db":           {"database", "databases"},
	"database":     {"database", "databases"},
	"queue":        {"queue", "queues"},
	"cache":        {"cache", "caches"},
	"infra":        {"infrastructure component", "infrastructure components"},
	"api":          {"external API", "external APIs"},
	"external_api": {"external API", "external APIs"},
	"endpoint":     {"endpoint", "endpoints"},
	"note":         {"note", "notes"},
}

// typeNoun maps an ID prefix to a friendly noun for narrative output.
func typeNoun(prefix string) noun {
	if nn, ok := typeNouns[prefix]; ok {
		return nn
	}
	return noun{"node", "nodes"}
}

// clause is a lowercase phrase that becomes a sentence of the narrative.
type clause string

// sentence capitalizes the clause and ends it with a full stop.
func (c clause) sentence() string {
	if c == "" {
		return "."
	}
	return strings.ToUpper(string(c[:1])) + string(c[1:]) + "."
}
