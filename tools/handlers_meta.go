package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/olgasafonova/ridge/internal/detector"
	"github.com/olgasafonova/ridge/internal/drift"
	"github.com/olgasafonova/ridge/internal/safepath"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// =============================================================================
// arch_snapshot
// =============================================================================

type ArchSnapshotArgs struct {
	Path       string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo       string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	OutputFile string `json:"output_file,omitempty" jsonschema:"Path to write the snapshot JSON to. Pass the same path to arch_diff later to detect drift. Defaults to a generated filename when omitted."`
	Label      string `json:"label,omitempty" jsonschema:"Human-readable name recorded in the snapshot, such as a release or milestone (e.g. v2.0-baseline)."`
	ScanControl
}

type ArchSnapshotResult struct {
	File      string `json:"file"`
	NodeCount int    `json:"node_count"`
	EdgeCount int    `json:"edge_count"`
	Summary   string `json:"summary"`
	PartialScan
}

func (h *HandlerRegistry) archSnapshot(ctx context.Context, args ArchSnapshotArgs) (*ArchSnapshotResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	// A truncated scan still yields a snapshot; its coverage records the
	// truncation so a later arch_diff can say the baseline was partial.
	result, err := h.cachedScan(ctx, path, alias, args.toScanOptions())
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}

	outFile := args.OutputFile
	if outFile == "" {
		outFile = filepath.Join(path, "architecture.snapshot.json")
	}
	if err := (safepath.OutputPath{File: outFile, BaseDir: path}).Validate(); err != nil {
		return nil, fmt.Errorf("invalid output file path: %w", err)
	}

	coverage := result.Coverage()
	snap, err := drift.Save(result.Graph, outFile, args.Label, &coverage)
	if err != nil {
		return nil, fmt.Errorf("saving snapshot: %w", err)
	}

	return &ArchSnapshotResult{
		File:        outFile,
		NodeCount:   len(snap.Nodes),
		EdgeCount:   len(snap.Edges),
		Summary:     fmt.Sprintf("Saved snapshot with %d nodes and %d edges to %s", len(snap.Nodes), len(snap.Edges), outFile),
		PartialScan: partialScan(result),
	}, nil
}

// =============================================================================
// arch_metrics
// =============================================================================

type ArchMetricsArgs struct {
	Path string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	ScanControl
}

type ArchMetricsResult struct {
	*detector.Metrics
	Summary string `json:"summary"`
	PartialScan
}

func (h *HandlerRegistry) archMetrics(ctx context.Context, args ArchMetricsArgs) (*ArchMetricsResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	graph, partial, err := h.scanPath(ctx, path, alias, args.ScanControl)
	if err != nil {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}

	metrics := detector.ComputeMetrics(graph)

	return &ArchMetricsResult{
		Metrics: metrics,
		Summary: fmt.Sprintf("Analyzed %d components: avg coupling %.1f, avg instability %.2f, max depth %d",
			graph.NodeCount(), metrics.AvgCoupling, metrics.AvgInstability, metrics.MaxDepth),
		PartialScan: partial,
	}, nil
}

// =============================================================================
// arch_explain
// =============================================================================

type ArchExplainArgs struct {
	Path     string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo     string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	Question string `json:"question,omitempty" jsonschema:"Specific question to answer about the architecture (e.g. why is the API layer coupled to storage). Omit for a general structural overview."`
	ScanControl
}

type ArchExplainResult struct {
	Explanation string   `json:"explanation"`
	Evidence    []string `json:"evidence"`
	PartialScan
}

func (h *HandlerRegistry) archExplain(ctx context.Context, args ArchExplainArgs) (*ArchExplainResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	graph, partial, err := h.scanPath(ctx, path, alias, args.ScanControl)
	if err != nil {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}

	boundaries, _ := detector.DetectBoundaries(path)
	explanation := detector.ExplainArchitecture(graph, boundaries)

	// Build evidence from patterns, decisions, and risks
	var evidence []string
	evidence = append(evidence, "Topology: "+explanation.TopologyReason)
	for _, p := range explanation.Patterns {
		evidence = append(evidence, "Pattern: "+p)
	}
	for _, d := range explanation.KeyDecisions {
		evidence = append(evidence, "Decision: "+d)
	}
	for _, r := range explanation.Risks {
		evidence = append(evidence, "Risk: "+r)
	}

	return &ArchExplainResult{
		Explanation: explanation.Summary,
		Evidence:    evidence,
		PartialScan: partial,
	}, nil
}

// =============================================================================
// arch_recommend
// =============================================================================

type ArchRecommendArgs struct {
	Path  string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo  string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	Focus string `json:"focus,omitempty" jsonschema:"Return only recommendations in this category, matched exactly against a recommendation's category field. Omit to return all categories."`
	ScanControl
}

type ArchRecommendResult struct {
	Recommendations []detector.Recommendation `json:"recommendations"`
	Summary         string                    `json:"summary"`
	MetricsSnapshot *detector.Metrics         `json:"metrics_snapshot"`
	PartialScan
}

func (h *HandlerRegistry) archRecommend(ctx context.Context, args ArchRecommendArgs) (*ArchRecommendResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	graph, partial, err := h.scanPath(ctx, path, alias, args.ScanControl)
	if err != nil {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}

	customRules, _ := h.loadCustomRules(path)
	violations := detector.ValidateGraph(graph, customRules)
	metrics := detector.ComputeMetrics(graph)
	boundaries, _ := detector.DetectBoundaries(path)
	explanation := detector.ExplainArchitecture(graph, boundaries)

	recs := detector.RecommendArchitecture(graph, violations, metrics, explanation)
	recs = filterRecommendations(recs, args.Focus)

	if recs == nil {
		recs = []detector.Recommendation{}
	}

	return &ArchRecommendResult{
		Recommendations: recs,
		Summary:         fmt.Sprintf("Generated %d recommendations for %s", len(recs), path),
		MetricsSnapshot: metrics,
		PartialScan:     partial,
	}, nil
}

// inRepoRulesEnv opts users into loading .arch-rules.yaml from inside an
// analyzed repo. Without it, the file is ignored: an attacker who controls
// the scanned content (third-party repo, prompt-injection-reachable path)
// could otherwise ship a rules file that downgrades their own violations.
const inRepoRulesEnv = "RIDGE_ALLOW_INREPO_RULES"

// rulesFileName is the custom-rules file read from the repo root.
const rulesFileName = ".arch-rules.yaml"

// loadCustomRules returns the parsed .arch-rules.yaml from the repo root, or
// nil if no rules file exists, the opt-in env var is unset, or parsing fails.
// In the last two cases the file's rules did not run, so it also returns an
// unchecked entry saying why; a missing file is not unchecked, there was
// nothing to run.
func (h *HandlerRegistry) loadCustomRules(repoPath string) (*detector.RulesConfig, []detector.Unchecked) {
	rulesPath := filepath.Join(repoPath, rulesFileName)
	if _, err := os.Stat(rulesPath); err != nil {
		return nil, nil
	}
	if os.Getenv(inRepoRulesEnv) != "1" {
		h.logger.Warn(
			"ignored .arch-rules.yaml inside analyzed repo (confused-deputy risk); set env=1 to opt in for trusted repos",
			"path", rulesPath,
			"env", inRepoRulesEnv,
		)
		return nil, rulesNotRun("ignored inside the analyzed repo; the server operator opts in with " + inRepoRulesEnv + "=1")
	}
	rules, err := detector.LoadRules(rulesPath)
	if err != nil {
		h.logger.Warn("failed to parse custom rules", "path", rulesPath, "error", err)
		return nil, rulesNotRun(err.Error())
	}
	return rules, nil
}

// rulesNotRun builds the unchecked entry for a rules file that did not load.
func rulesNotRun(reason string) []detector.Unchecked {
	return []detector.Unchecked{{Check: "custom_rules", Subject: rulesFileName, Reason: reason}}
}

// filterRecommendations returns recs unchanged when category is empty, or only
// recommendations matching the requested category.
func filterRecommendations(recs []detector.Recommendation, category string) []detector.Recommendation {
	if category == "" {
		return recs
	}
	out := make([]detector.Recommendation, 0, len(recs))
	for _, r := range recs {
		if r.Category == category {
			out = append(out, r)
		}
	}
	return out
}
