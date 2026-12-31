package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/olgasafonova/ridge/internal/drift"
	"github.com/olgasafonova/ridge/internal/model"
)

// initDriftTestRepo creates a temp git repo holding a minimal Go module across
// two commits, and returns the repo path plus the sha of the first commit. The
// second commit adds a package, so a diff between the two has something to
// report.
func initDriftTestRepo(t *testing.T) (repoPath, firstCommit string) {
	t.Helper()
	dir := t.TempDir()

	runGit(t, dir, "init")
	runGit(t, dir, "checkout", "-b", "main")

	writeTestFile(t, dir, "go.mod", "module example.com/app\n\ngo 1.22\n")
	writeTestFile(t, dir, "cmd/api/main.go", "package main\n\nfunc main() {}\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "first commit")
	firstCommit = strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	writeTestFile(t, dir, "internal/store/store.go", "package store\n\ntype Store struct{}\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "second commit")

	return dir, firstCommit
}

// runGit runs a git command in dir as a test user and returns what it printed.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@test.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %s: %v", args, string(out), err)
	}
	return string(out)
}

// writeDriftSnapshot saves a baseline snapshot inside repoPath and returns its
// path. It has to live inside the repo because archDiff runs the snapshot file
// through OutputPath.Validate against the scan root.
func writeDriftSnapshot(t *testing.T, repoPath string) string {
	t.Helper()
	snapshotFile := filepath.Join(repoPath, "baseline.json")
	if _, err := drift.Save(renderFixtureGraph(), snapshotFile, "baseline", nil); err != nil {
		t.Fatalf("drift.Save failed: %v", err)
	}
	return snapshotFile
}

// TestArchDiff_RejectsBadInput covers every guard archDiff runs before it
// loads a snapshot or scans anything.
func TestArchDiff_RejectsBadInput(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "go.mod", "module example.com/app\n\ngo 1.22\n")

	tests := []struct {
		name    string
		args    ArchDiffArgs
		wantErr string
	}{
		{"neither path nor repo", ArchDiffArgs{SnapshotFile: "snap.json"}, "either path or repo is required"},
		{"path does not exist", ArchDiffArgs{Path: "/nonexistent/ridge/fixture", SnapshotFile: "snap.json"}, "path does not exist"},
		{"snapshot file missing from args", ArchDiffArgs{Path: repo}, "snapshot_file is required"},
		{
			name:    "snapshot file escapes the scan root",
			args:    ArchDiffArgs{Path: repo, SnapshotFile: filepath.Join(repo, "..", "outside.json")},
			wantErr: "invalid snapshot file path",
		},
		{
			name:    "snapshot file does not exist on disk",
			args:    ArchDiffArgs{Path: repo, SnapshotFile: filepath.Join(repo, "absent.json")},
			wantErr: "loading snapshot",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandlerRegistry(testLogger())
			_, err := h.archDiff(context.Background(), tt.args)
			if err == nil {
				t.Fatalf("expected an error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q; want it to contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// TestArchDiff_ComparesSnapshotAgainstCurrent is the happy path: a baseline
// snapshot of a different shape must produce changes, with the refs labelled so
// the caller can tell which side is which.
func TestArchDiff_ComparesSnapshotAgainstCurrent(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "go.mod", "module example.com/app\n\ngo 1.22\n")
	writeTestFile(t, repo, "cmd/api/main.go", "package main\n\nfunc main() {}\n")
	snapshotFile := writeDriftSnapshot(t, repo)

	h := NewHandlerRegistry(testLogger())
	report, err := h.archDiff(context.Background(), ArchDiffArgs{Path: repo, SnapshotFile: snapshotFile})
	if err != nil {
		t.Fatalf("archDiff failed: %v", err)
	}

	if report.BaseRef != snapshotFile {
		t.Errorf("BaseRef: want the snapshot path %q, got %q", snapshotFile, report.BaseRef)
	}
	if report.CompareRef != "current" {
		t.Errorf("CompareRef: want current, got %q", report.CompareRef)
	}
	if !report.HasChanges() {
		t.Error("the snapshot describes a different architecture, so changes were expected")
	}
	if report.Summary == "" {
		t.Error("expected a summary on the diff report")
	}
	// writeDriftSnapshot saves without coverage, as snapshots written before
	// coverage existed do, so the diff must say the baseline is unknown.
	assertNotComparableBecause(t, report, "base scan coverage was not recorded")
}

// TestArchDrift_RejectsBadInput covers the argument guards and the checkout
// failure path, where the error has to say which ref was at fault.
func TestArchDrift_RejectsBadInput(t *testing.T) {
	repo, _ := initDriftTestRepo(t)

	tests := []struct {
		name    string
		args    ArchDriftArgs
		wantErr string
	}{
		{"neither path nor repo", ArchDriftArgs{BaseRef: "HEAD"}, "either path or repo is required"},
		{"path does not exist", ArchDriftArgs{Path: "/nonexistent/ridge/fixture", BaseRef: "HEAD"}, "path does not exist"},
		{"base ref missing", ArchDriftArgs{Path: repo}, "base_ref is required"},
		{"base ref does not resolve", ArchDriftArgs{Path: repo, BaseRef: "no-such-ref"}, "checking out base ref"},
		{"head ref does not resolve", ArchDriftArgs{Path: repo, BaseRef: "HEAD", HeadRef: "no-such-ref"}, "checking out head ref"},
		{"base ref is shell-unsafe", ArchDriftArgs{Path: repo, BaseRef: "HEAD;rm -rf /"}, "invalid ref"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandlerRegistry(testLogger())
			_, err := h.archDrift(context.Background(), tt.args)
			if err == nil {
				t.Fatalf("expected an error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q; want it to contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// TestArchDrift_ComparesTwoRefs walks the two-worktree path and checks that the
// package added in the second commit shows up as drift, with head_ref
// defaulting to HEAD.
func TestArchDrift_ComparesTwoRefs(t *testing.T) {
	repo, firstCommit := initDriftTestRepo(t)

	h := NewHandlerRegistry(testLogger())
	report, err := h.archDrift(context.Background(), ArchDriftArgs{Path: repo, BaseRef: firstCommit})
	if err != nil {
		t.Fatalf("archDrift failed: %v", err)
	}

	if report.BaseRef != firstCommit {
		t.Errorf("BaseRef: want %q, got %q", firstCommit, report.BaseRef)
	}
	if report.CompareRef != "HEAD" {
		t.Errorf("CompareRef: want HEAD when head_ref is omitted, got %q", report.CompareRef)
	}
	if !report.HasChanges() {
		t.Error("the second commit adds a package, so drift was expected")
	}
	// Both refs parse cleanly and neither scan hits a limit, so the diff
	// reflects the code alone.
	assertComparable(t, report)
}

// TestArchDrift_SameRefHasNoChanges is the control for the test above: diffing
// a ref against itself must come back clean, which is what makes a non-empty
// diff meaningful.
func TestArchDrift_SameRefHasNoChanges(t *testing.T) {
	repo, _ := initDriftTestRepo(t)

	h := NewHandlerRegistry(testLogger())
	report, err := h.archDrift(context.Background(), ArchDriftArgs{Path: repo, BaseRef: "HEAD", HeadRef: "HEAD"})
	if err != nil {
		t.Fatalf("archDrift failed: %v", err)
	}
	if report.HasChanges() {
		t.Errorf("HEAD against itself should be unchanged, got %d changes", len(report.Changes))
	}
}

// TestCheckoutAndScan covers the shared worktree helper directly: the happy
// path returns a scanned graph plus a cleanup that removes the worktree, and
// the failure path names the role so the caller knows which argument to fix.
func TestCheckoutAndScan(t *testing.T) {
	repo, firstCommit := initDriftTestRepo(t)
	h := NewHandlerRegistry(testLogger())

	t.Run("scans the checked-out ref", func(t *testing.T) {
		scanned, cleanup, err := h.checkoutAndScan(context.Background(), commitScan{repoPath: repo, hash: firstCommit}, "base")
		if err != nil {
			t.Fatalf("checkoutAndScan failed: %v", err)
		}
		defer cleanup()

		if scanned == nil || scanned.Graph == nil {
			t.Fatal("expected a graph from the scanned worktree")
		}
		if scanned.Graph.NodeCount() == 0 {
			t.Error("the first commit holds a Go module, so the graph should have nodes")
		}
	})

	t.Run("names the role in the checkout error", func(t *testing.T) {
		_, cleanup, err := h.checkoutAndScan(context.Background(), commitScan{repoPath: repo, hash: "no-such-ref"}, "head")
		if err == nil {
			cleanup()
			t.Fatal("expected an error for an unresolvable ref")
		}
		if !strings.Contains(err.Error(), "checking out head ref") {
			t.Errorf("error = %q; want it to name the head role", err.Error())
		}
	})
}

// TestArchDriftExplain_AddsNarrative checks the wrapper returns both halves:
// the structured report and the templated narrative built from it.
func TestArchDriftExplain_AddsNarrative(t *testing.T) {
	repo, firstCommit := initDriftTestRepo(t)

	h := NewHandlerRegistry(testLogger())
	res, err := h.archDriftExplain(context.Background(), ArchDriftExplainArgs{Path: repo, BaseRef: firstCommit})
	if err != nil {
		t.Fatalf("archDriftExplain failed: %v", err)
	}

	if res.Report == nil {
		t.Fatal("expected the underlying diff report to be carried through")
	}
	if res.Report.CompareRef != "HEAD" {
		t.Errorf("CompareRef: want HEAD, got %q", res.Report.CompareRef)
	}
	if res.Narrative == "" {
		t.Fatal("expected a narrative alongside the report")
	}
	if !strings.Contains(res.Narrative, firstCommit) {
		t.Errorf("narrative should name the base ref, got %q", res.Narrative)
	}
}

// TestArchDriftExplain_PropagatesDriftError verifies the wrapper fails on the
// same conditions archDrift does rather than returning an empty narrative.
func TestArchDriftExplain_PropagatesDriftError(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	_, err := h.archDriftExplain(context.Background(), ArchDriftExplainArgs{Path: t.TempDir()})
	if err == nil {
		t.Fatal("expected the missing base_ref error to propagate, got nil")
	}
	if !strings.Contains(err.Error(), "base_ref is required") {
		t.Errorf("error = %q; want it to contain %q", err.Error(), "base_ref is required")
	}
}

// The fixture's second commit adds internal/store. Skipping internal on both
// refs leaves nothing to compare, which proves the option reached both scans.
func TestArchDriftTools_ApplySkipDirsToBothRefs(t *testing.T) {
	repo, firstCommit := initDriftTestRepo(t)
	h := NewHandlerRegistry(testLogger())
	args := ArchDriftArgs{
		Path:        repo,
		BaseRef:     firstCommit,
		ScanControl: ScanControl{SkipDirs: []string{"internal"}},
	}

	tools := map[string]func() (*model.DiffReport, error){
		"arch_drift": func() (*model.DiffReport, error) { return h.archDrift(context.Background(), args) },
		"arch_drift_explain": func() (*model.DiffReport, error) {
			res, err := h.archDriftExplain(context.Background(), ArchDriftExplainArgs(args))
			if err != nil {
				return nil, err
			}
			return res.Report, nil
		},
	}
	for name, run := range tools {
		t.Run(name, func(t *testing.T) {
			report, err := run()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if report.HasChanges() {
				t.Fatalf("internal/ skipped on both refs, so no drift expected; got %+v", report.Changes)
			}
		})
	}
}

// A client call is checked against the input schema before the handler runs,
// so this is the path that used to answer "unexpected additional properties".
func TestArchDriftTools_AcceptScanControlsOverTheWire(t *testing.T) {
	repo, firstCommit := initDriftTestRepo(t)
	session := connectForSchemas(t)

	for _, tool := range []string{"arch_drift", "arch_drift_explain"} {
		t.Run(tool, func(t *testing.T) {
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: tool,
				Arguments: map[string]any{
					"path":          repo,
					"base_ref":      firstCommit,
					"skip_dirs":     []string{"internal"},
					"skip_globs":    []string{"**/*.md"},
					"include_tests": true,
				},
			})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if res.IsError {
				t.Fatalf("%s rejected the call: %+v", tool, res.Content)
			}
		})
	}
}

// TestArchDiff_FreshSnapshotIsComparable closes the loop: arch_snapshot now
// records its scan's coverage, so diffing the unchanged tree against it must
// come back comparable and clean.
func TestArchDiff_FreshSnapshotIsComparable(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, repo, "go.mod", "module example.com/app\n\ngo 1.22\n")
	writeTestFile(t, repo, "cmd/api/main.go", "package main\n\nfunc main() {}\n")
	snapshotFile := filepath.Join(repo, "baseline.snapshot.json")

	h := NewHandlerRegistry(testLogger())
	if _, err := h.archSnapshot(context.Background(), ArchSnapshotArgs{Path: repo, OutputFile: snapshotFile}); err != nil {
		t.Fatalf("archSnapshot failed: %v", err)
	}
	report, err := h.archDiff(context.Background(), ArchDiffArgs{Path: repo, SnapshotFile: snapshotFile})
	if err != nil {
		t.Fatalf("archDiff failed: %v", err)
	}
	assertComparable(t, report)
	if report.HasChanges() {
		t.Errorf("unchanged tree should diff clean, got %v", report.Changes)
	}
}

// assertComparable fails unless the report carries coverage for both sides
// and calls the diff directly comparable.
func assertComparable(t *testing.T, report *model.DiffReport) {
	t.Helper()
	if report.Coverage == nil {
		t.Fatal("coverage missing from the diff report")
	}
	if !report.Coverage.Comparable {
		t.Errorf("want comparable, got reasons %v", report.Coverage.Reasons)
	}
	if !report.Coverage.Base.Recorded {
		t.Error("base coverage not recorded")
	}
	if report.Coverage.Compare.FilesAnalyzed == 0 {
		t.Error("compare coverage counted no analyzed files")
	}
}

// assertNotComparableBecause fails unless the report is marked not directly
// comparable with a reason containing want.
func assertNotComparableBecause(t *testing.T, report *model.DiffReport, want string) {
	t.Helper()
	if !report.NotComparable() {
		t.Fatalf("want not comparable, got coverage %+v", report.Coverage)
	}
	if got := strings.Join(report.Coverage.Reasons, "; "); !strings.Contains(got, want) {
		t.Errorf("reasons = %q; want %q", got, want)
	}
}
