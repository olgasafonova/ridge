package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/olgasafonova/ridge/internal/detector"
	"github.com/olgasafonova/ridge/internal/drift"
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/safepath"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// =============================================================================
// arch_validate
// =============================================================================

type ArchValidateArgs struct {
	Path string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	// Baseline selects the known-violations ratchet mode: "" (off),
	// "write" (save current violations as the accepted baseline), or
	// "check" (fail only on violations not in the baseline).
	Baseline     string `json:"baseline,omitempty" jsonschema:"Known-violations ratchet mode: omit to report every violation, write to record the current violations as the accepted baseline, or check to fail only on violations absent from that baseline."`
	BaselineFile string `json:"baseline_file,omitempty" jsonschema:"Path to the baseline file that the baseline mode reads or writes. Defaults to a conventional path in the codebase when omitted."`
	ScanControl
}

type ArchValidateResult struct {
	Valid         bool     `json:"valid"`
	Violations    []string `json:"violations"`
	NewViolations []string `json:"new_violations,omitempty"`
	Grandfathered int      `json:"grandfathered,omitempty"`
	BaselineFile  string   `json:"baseline_file,omitempty"`
	// Unchecked lists checks that could not run ("check: subject: reason").
	// Valid and Violations cover only the checks that ran.
	Unchecked []string `json:"unchecked,omitempty"`
	// Coverage is what the scan behind the validation covered. Violations in
	// files that failed to parse, or past a scan limit, are not reported.
	Coverage *model.ScanCoverage `json:"coverage,omitempty"`
	Summary  string              `json:"summary"`
}

func (h *HandlerRegistry) archValidate(ctx context.Context, args ArchValidateArgs) (*ArchValidateResult, error) {
	path, alias, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}

	// Side by side, so each has the whole time limit (see scanAndSearch).
	var (
		opts        = args.toScanOptions()
		environment detector.ValidationReport
		wg          sync.WaitGroup
	)
	wg.Go(func() { environment = h.checkConfigFiles(ctx, path, opts.Timeout) })
	scanned, err := h.cachedScan(ctx, path, alias, opts)
	wg.Wait()
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		return nil, fmt.Errorf("scanning codebase: %w", err)
	}

	customRules, unchecked := h.loadCustomRules(path)
	report := detector.Validate(scanned.Graph, customRules, environment)
	result, err := validateResult(args, path, report.Violations)
	if err != nil {
		return nil, err
	}
	addValidationScope(result, append(unchecked, report.Unchecked...), scanned.Coverage())
	return result, nil
}

// validateResult builds the result for the requested baseline mode.
func validateResult(args ArchValidateArgs, path string, detectedViolations []detector.Violation) (*ArchValidateResult, error) {
	if args.Baseline == "" {
		violations := formatViolations(detectedViolations)
		return &ArchValidateResult{
			Valid:      len(violations) == 0,
			Violations: violations,
			Summary:    fmt.Sprintf("Validation complete: %d violations found", len(violations)),
		}, nil
	}

	file, err := baselineFilePath(args.BaselineFile, path)
	if err != nil {
		return nil, err
	}
	switch args.Baseline {
	case "write":
		return writeValidateBaseline(file, detectedViolations)
	case "check":
		return checkValidateBaseline(file, detectedViolations)
	default:
		return nil, fmt.Errorf("invalid baseline mode %q: must be \"write\" or \"check\" (or omit for plain validation)", args.Baseline)
	}
}

// addValidationScope records what the validation could not see and says so
// in the summary, so a zero reads as "none in the checks that ran" rather
// than "none".
func addValidationScope(result *ArchValidateResult, unchecked []detector.Unchecked, coverage model.ScanCoverage) {
	result.Coverage = &coverage
	for _, u := range unchecked {
		result.Unchecked = append(result.Unchecked, u.String())
	}
	if len(unchecked) > 0 {
		result.Summary += fmt.Sprintf(". %d %s did not run, so the result covers only the checks that ran (see unchecked)",
			len(unchecked), pluralChecks(len(unchecked)))
	}
	if incomplete := scanGap(coverage); incomplete != "" {
		result.Summary += ". The scan was incomplete (" + incomplete + "), so violations in the files it missed are not reported"
	}
}

// pluralChecks returns "check" or "checks" for n.
func pluralChecks(n int) string {
	if n == 1 {
		return "check"
	}
	return "checks"
}

// scanGap describes what the scan missed, or returns "" when it saw
// everything it walked.
func scanGap(coverage model.ScanCoverage) string {
	var gaps []string
	if coverage.FilesFailed > 0 {
		gaps = append(gaps, fmt.Sprintf("%d files failed to parse", coverage.FilesFailed))
	}
	if coverage.Truncated {
		gaps = append(gaps, "a scan limit was hit")
	}
	return strings.Join(gaps, "; ")
}

// formatViolations renders violations in the [severity] rule: detail shape
// used across validation results.
func formatViolations(violations []detector.Violation) []string {
	out := make([]string, 0, len(violations))
	for _, v := range violations {
		out = append(out, fmt.Sprintf("[%s] %s: %s", v.Severity, v.Rule, v.Detail))
	}
	return out
}

// baselineFilePath resolves the baseline location: explicit override or the
// default .arch-known-violations.json at the repo root. The path is contained
// to the scanned repo in both modes — write for obvious reasons, check so a
// crafted baseline_file can't read files outside the repo.
func baselineFilePath(override, repoPath string) (string, error) {
	file := override
	if file == "" {
		file = filepath.Join(repoPath, detector.BaselineFileName)
	}
	if err := (safepath.OutputPath{File: file, BaseDir: repoPath}).Validate(); err != nil {
		return "", fmt.Errorf("invalid baseline file path: %w", err)
	}
	return file, nil
}

// writeValidateBaseline grandfathers the current violation set: subsequent
// baseline="check" runs fail only on violations that aren't in this file.
// This is the adoption ratchet — strict rules on a legacy codebase without a
// red build on day one. Commit the file so the whole team shares the ratchet.
func writeValidateBaseline(file string, detected []detector.Violation) (*ArchValidateResult, error) {
	baseline := detector.NewBaseline(detected)
	if err := detector.SaveBaseline(file, baseline); err != nil {
		return nil, err
	}
	formatted := formatViolations(detected)
	return &ArchValidateResult{
		Valid:        len(formatted) == 0,
		Violations:   formatted,
		BaselineFile: file,
		Summary:      fmt.Sprintf("Baseline written: %d known violations grandfathered to %s; future baseline=\"check\" runs fail only on new violations", len(baseline.Violations), file),
	}, nil
}

// checkValidateBaseline validates against the saved baseline. Valid reflects
// only NEW violations; the full list stays in Violations so a baseline can
// change the verdict but never hide findings.
func checkValidateBaseline(file string, detected []detector.Violation) (*ArchValidateResult, error) {
	baseline, err := detector.LoadBaseline(file)
	if err != nil {
		if os.IsNotExist(errors.Unwrap(err)) {
			return nil, fmt.Errorf("no baseline found at %s: run arch_validate with baseline=\"write\" first to grandfather current violations", file)
		}
		return nil, err
	}
	fresh, grandfathered := detector.SplitKnown(detected, baseline)
	formatted := formatViolations(detected)
	return &ArchValidateResult{
		Valid:         len(fresh) == 0,
		Violations:    formatted,
		NewViolations: formatViolations(fresh),
		Grandfathered: grandfathered,
		BaselineFile:  file,
		Summary:       fmt.Sprintf("Validation complete: %d violations found (%d new, %d grandfathered by baseline)", len(formatted), len(fresh), grandfathered),
	}, nil
}

// =============================================================================
// arch_history
// =============================================================================

type ArchHistoryArgs struct {
	Path  string `json:"path,omitempty" jsonschema:"Absolute filesystem path to the codebase to analyze. Supply either path or repo; path takes precedence when both are set."`
	Repo  string `json:"repo,omitempty" jsonschema:"Alias of a codebase previously registered with arch_registry_add, used instead of path. Supply either path or repo; path takes precedence when both are set."`
	Limit int    `json:"limit,omitempty" jsonschema:"Number of commits to analyze, most recent first. Defaults to 10 when unset; capped at 20."`
	ScanControl
}

type ArchHistoryResult struct {
	Entries []drift.HistoryEntry `json:"entries"`
	Summary string               `json:"summary"`
	// ScanWarning is set when at least one commit's scan stopped at a limit.
	// The coverage of each entry tells which.
	ScanWarning string `json:"scan_warning,omitempty"`
}

// scanResult holds the output of scanning a single commit in parallel.
type scanResult struct {
	graph *model.ArchGraph // nil when the commit could not be scanned
	entry drift.HistoryEntry
}

// cut reports whether the scan of the commit stopped at a limit.
func (r *scanResult) cut() bool { return r.entry.Coverage != nil }

// failed reports whether the commit could not be checked out or scanned.
func (r *scanResult) failed() bool { return r.entry.ScanError != "" }

func (h *HandlerRegistry) archHistory(ctx context.Context, args ArchHistoryArgs) (*ArchHistoryResult, error) {
	path, _, err := h.resolveRepoPath(args.Path, args.Repo)
	if err != nil {
		return nil, err
	}
	if err := safepath.ValidateScanPath(path); err != nil {
		return nil, err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}

	commits, err := drift.GetSignificantCommits(ctx, path, limit)
	if err != nil {
		return nil, fmt.Errorf("getting git history: %w", err)
	}

	results, err := h.scanCommitsParallel(ctx, path, commits, args.toScanOptions())
	if err != nil {
		return nil, err
	}

	annotateChangesFromPrev(results)
	return historyResult(results), nil
}

// historyResult collects the entries. The summary counts the commits that were
// scanned in part or not at all, so a reader of the summary alone learns that
// some numbers are not the whole picture.
func historyResult(results []scanResult) *ArchHistoryResult {
	res := &ArchHistoryResult{Entries: make([]drift.HistoryEntry, len(results))}
	var cut, failed int
	for i := range results {
		r := &results[i]
		res.Entries[i] = r.entry
		if r.cut() {
			cut++
		}
		if r.failed() {
			failed++
		}
	}

	res.Summary = fmt.Sprintf("Analyzed %d commits", len(results))
	if cut > 0 {
		res.Summary += fmt.Sprintf("; %d only in part, because the scan stopped at a limit (see coverage)", cut)
		res.ScanWarning = scanLimitWarning
	}
	if failed > 0 {
		res.Summary += fmt.Sprintf("; %d not at all (see scan_error)", failed)
	}
	return res
}

// scanCommitsParallel checks out each commit in its own worktree and scans it,
// up to 4 concurrently. Each goroutine writes to its own slot, so no locking
// is needed. Per-commit scan failures are non-fatal: the entry survives with
// zero counts and a scan_error. opts applies to every commit's scan, so the
// entries stay comparable with each other.
func (h *HandlerRegistry) scanCommitsParallel(ctx context.Context, path string, commits []drift.GitLogEntry, opts scanner.ScanOptions) ([]scanResult, error) {
	results := make([]scanResult, len(commits))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(4)

	for idx, c := range commits {
		results[idx].entry = drift.HistoryEntry{
			Ref:     c.Hash[:8],
			Date:    c.Date,
			Message: c.Message,
		}
		g.Go(func() error {
			h.scanCommitInto(gctx, commitScan{repoPath: path, hash: c.Hash, opts: opts}, &results[idx])
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("scanning commits: %w", err)
	}
	return results, nil
}

// commitScan names one commit of a repo and the options to scan it with.
type commitScan struct {
	repoPath string
	hash     string
	opts     scanner.ScanOptions
}

// scanCommitInto checks out a single commit and populates the result's graph
// and entry counts. An error goes into the entry, so one bad commit doesn't
// abort the whole history scan. A scan that stopped at a limit keeps its
// partial graph, and the entry's coverage says so.
func (h *HandlerRegistry) scanCommitInto(ctx context.Context, c commitScan, r *scanResult) {
	worktree, cleanup, err := drift.CheckoutRef(ctx, c.repoPath, c.hash)
	if err != nil {
		r.entry.ScanError = "checkout failed: " + err.Error()
		return
	}
	defer cleanup()
	scanned, err := h.scanWithTopology(ctx, worktree, c.opts)
	if err != nil && !errors.Is(err, scanner.ErrLimitReached) {
		r.entry.ScanError = "scan failed: " + err.Error()
		return
	}
	graph := scanned.Graph
	r.graph = graph
	r.entry.Coverage = partialScan(scanned).Coverage
	r.entry.NodeCount = graph.NodeCount()
	r.entry.EdgeCount = graph.EdgeCount()
	r.entry.Topology = string(graph.Topology)
}

// annotateChangesFromPrev records the number of drift changes between each
// commit and the one before it. Results arrive most recent first. The count is
// left out when either commit was cut or failed: partial graphs differ by what
// each scan reached, so the number would not describe the code. The oldest
// entry has nothing before it and gets 0.
func annotateChangesFromPrev(results []scanResult) {
	for i := range results {
		current := &results[i]
		if current.cut() || current.failed() {
			continue
		}
		if i == len(results)-1 {
			current.entry.ChangesFromPrevious = new(0)
			continue
		}
		previous := &results[i+1]
		if previous.cut() || previous.failed() {
			continue
		}
		report := drift.Compare(previous.graph, current.graph)
		current.entry.ChangesFromPrevious = new(len(report.Changes))
	}
}
