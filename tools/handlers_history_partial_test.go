package tools

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/drift"
)

// entryState is what a history entry tells the client about its scan.
type entryState struct {
	Nodes          int
	Cut            bool // coverage says the scan stopped at a limit
	CheckoutFailed bool // scan_error says the commit could not be checked out
	HasChangeCount bool // changes_from_previous is present
}

func stateOf(entry drift.HistoryEntry) entryState {
	return entryState{
		Nodes:          entry.NodeCount,
		Cut:            entry.Coverage != nil && entry.Coverage.Truncated,
		CheckoutFailed: strings.HasPrefix(entry.ScanError, "checkout failed: "),
		HasChangeCount: entry.ChangesFromPrevious != nil,
	}
}

// commitAll commits everything in dir, creating the repository on first use.
func commitAll(t *testing.T, dir, message string) {
	t.Helper()
	runGit(t, dir, "init")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", message)
}

// repoGrowingToSixPackages has five packages in its first commit and six in
// its second.
func repoGrowingToSixPackages(t *testing.T) string {
	t.Helper()
	repo := writeFivePackages(t)
	commitAll(t, repo, "five packages")
	writeTestFile(t, repo, "pkg5/a.go", "package pkg5\n\nfunc F() {}\n")
	commitAll(t, repo, "a sixth package")
	return repo
}

// repoWithBrokenFirstCommit deletes the file tree of the first of two commits
// from the git store. git log still lists the commit, but it can no longer be
// checked out.
func repoWithBrokenFirstCommit(t *testing.T) string {
	t.Helper()
	repo, firstCommit := initDriftTestRepo(t)
	tree := strings.TrimSpace(runGit(t, repo, "rev-parse", firstCommit+"^{tree}"))
	if err := os.Remove(filepath.Join(repo, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	return repo
}

func repoWithoutCode(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	writeTestFile(t, repo, "notes.txt", "no code yet\n")
	commitAll(t, repo, "notes only")
	return repo
}

// TestArchHistory_TellsCutFailedAndEmptyCommitsApart lists the wanted entries
// newest first, as the tool returns them.
func TestArchHistory_TellsCutFailedAndEmptyCommitsApart(t *testing.T) {
	const cutSummary = " only in part, because the scan stopped at a limit (see coverage)"
	tests := []struct {
		name        string
		repo        func(*testing.T) string
		maxFiles    int
		want        []entryState
		wantSummary string
		wantWarning string
	}{
		{
			name:        "both scans cut: counts are kept, changes are not counted",
			repo:        repoGrowingToSixPackages,
			maxFiles:    2,
			want:        []entryState{{Nodes: 2, Cut: true}, {Nodes: 2, Cut: true}},
			wantSummary: "Analyzed 2 commits; 2" + cutSummary,
			wantWarning: scanLimitWarning,
		},
		{
			name:        "only the newest cut: no change count against a whole graph",
			repo:        repoGrowingToSixPackages,
			maxFiles:    5,
			want:        []entryState{{Nodes: 5, Cut: true}, {Nodes: 5, HasChangeCount: true}},
			wantSummary: "Analyzed 2 commits; 1" + cutSummary,
			wantWarning: scanLimitWarning,
		},
		{
			name:        "failed checkout: no change count for the commit after it",
			repo:        repoWithBrokenFirstCommit,
			want:        []entryState{{Nodes: 2}, {CheckoutFailed: true}},
			wantSummary: "Analyzed 2 commits; 1 not at all (see scan_error)",
		},
		{
			name:        "commit without code: 0 nodes and nothing to explain",
			repo:        repoWithoutCode,
			want:        []entryState{{HasChangeCount: true}},
			wantSummary: "Analyzed 1 commits",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := ArchHistoryArgs{Path: tt.repo(t), ScanControl: ScanControl{MaxFiles: tt.maxFiles}}
			res, err := NewHandlerRegistry(testLogger()).archHistory(t.Context(), args)
			if err != nil {
				t.Fatal(err)
			}
			var got []entryState
			for _, entry := range res.Entries {
				got = append(got, stateOf(entry))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("entries\n got %+v\nwant %+v\n raw %+v", got, tt.want, res.Entries)
			}
			if res.Summary != tt.wantSummary {
				t.Errorf("summary\n got %q\nwant %q", res.Summary, tt.wantSummary)
			}
			if res.ScanWarning != tt.wantWarning {
				t.Errorf("scan_warning = %q, want %q", res.ScanWarning, tt.wantWarning)
			}
		})
	}
}
