package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/olgasafonova/ridge/internal/drift"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/safepath"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// =============================================================================
// arch_diff (compare against snapshot file)
// =============================================================================

type ArchDiffArgs struct {
	Path         string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo         string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	SnapshotFile string `json:"snapshot_file" jsonschema:"Path to a snapshot JSON file previously written by arch_snapshot, used as the baseline to diff the current codebase against."`
}

func (h *HandlerRegistry) archDiff(ctx context.Context, args ArchDiffArgs) (*model.DiffReport, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}
	if args.SnapshotFile == "" {
		return nil, fmt.Errorf("snapshot_file is required")
	}
	if err := (safepath.OutputPath{File: args.SnapshotFile, BaseDir: path}).Validate(); err != nil {
		return nil, fmt.Errorf("invalid snapshot file path: %w", err)
	}

	// Load baseline from snapshot
	snapshot, err := drift.Load(args.SnapshotFile)
	if err != nil {
		return nil, fmt.Errorf("loading snapshot: %w", err)
	}
	baseline := snapshot.ToGraph()

	// Scan current codebase
	result, scanErr := h.cachedScan(ctx, path, alias, scanner.DefaultScanOptions())
	if scanErr != nil && !errors.Is(scanErr, scanner.ErrLimitReached) {
		return nil, fmt.Errorf("scanning current codebase: %w", scanErr)
	}

	report := drift.Compare(baseline, result.Graph)
	report.BaseRef = args.SnapshotFile
	report.CompareRef = "current"
	drift.AttachCoverage(report, snapshot.BaselineCoverage(), result.Coverage())
	return report, nil
}

// =============================================================================
// arch_drift (compare two git refs)
// =============================================================================

type ArchDriftArgs struct {
	Path    string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo    string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	BaseRef string `json:"base_ref" jsonschema:"Git ref to treat as the before state (branch, tag, or commit sha). Required. Ridge checks it out into a temporary worktree and scans it."`
	HeadRef string `json:"head_ref,omitempty" jsonschema:"Git ref to treat as the after state. Defaults to HEAD when omitted."`
	ScanControl
}

func (h *HandlerRegistry) archDrift(ctx context.Context, args ArchDriftArgs) (*model.DiffReport, error) {
	path, _, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}
	if args.BaseRef == "" {
		return nil, fmt.Errorf("base_ref is required")
	}
	headRef := args.HeadRef
	if headRef == "" {
		headRef = "HEAD"
	}

	opts := args.toScanOptions()
	baseScan, baseCleanup, err := h.checkoutAndScan(ctx, commitScan{repoPath: path, hash: args.BaseRef, opts: opts}, "base")
	if err != nil {
		return nil, err
	}
	defer baseCleanup()

	headScan, headCleanup, err := h.checkoutAndScan(ctx, commitScan{repoPath: path, hash: headRef, opts: opts}, "head")
	if err != nil {
		return nil, err
	}
	defer headCleanup()

	report := drift.Compare(baseScan.Graph, headScan.Graph)
	report.BaseRef = args.BaseRef
	report.CompareRef = headRef
	drift.AttachCoverage(report, baseScan.Coverage(), headScan.Coverage())
	return report, nil
}

// checkoutAndScan checks out a git ref into a worktree and scans it with the
// ref's scan options, returning the full result so the caller can report the
// scan's coverage beside the diff. A scan that stopped at a limit is not an
// error: its coverage marks the diff as not directly comparable. Both refs of a
// drift get the same options, so the two graphs stay comparable. The returned
// cleanup must be deferred by the caller. The worktree is transient (removed by
// cleanup), so the drift tools stay readOnlyHint=true. role is used in error
// messages ("base" / "head") so failures point at the right argument.
func (h *HandlerRegistry) checkoutAndScan(ctx context.Context, ref commitScan, role string) (*scanner.ScanResult, func(), error) {
	worktree, cleanup, err := drift.CheckoutRef(ctx, ref.repoPath, ref.hash)
	if err != nil {
		return nil, nil, fmt.Errorf("checking out %s ref %s: %w", role, ref.hash, err)
	}
	scanned, err := h.scanner.ScanWithOptions(ctx, worktree, ref.opts)
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		cleanup()
		return nil, nil, fmt.Errorf("scanning %s ref: %w", role, err)
	}
	return scanned, cleanup, nil
}

// =============================================================================
// arch_drift_explain (drift + narrative)
// =============================================================================

type ArchDriftExplainArgs struct {
	Path    string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo    string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	BaseRef string `json:"base_ref" jsonschema:"Git ref to treat as the before state (branch, tag, or commit sha). Required. Ridge checks it out into a temporary worktree and scans it."`
	HeadRef string `json:"head_ref,omitempty" jsonschema:"Git ref to treat as the after state. Defaults to HEAD when omitted."`
	ScanControl
}

type ArchDriftExplainResult struct {
	Narrative string            `json:"narrative"`
	Report    *model.DiffReport `json:"report"`
}

func (h *HandlerRegistry) archDriftExplain(ctx context.Context, args ArchDriftExplainArgs) (*ArchDriftExplainResult, error) {
	report, err := h.archDrift(ctx, ArchDriftArgs(args))
	if err != nil {
		return nil, err
	}
	return &ArchDriftExplainResult{
		Narrative: drift.Explain(report),
		Report:    report,
	}, nil
}
