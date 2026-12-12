package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// newFailureScanner returns a scanner whose ".bad" files always fail to
// analyze and whose ".ok" files always succeed, plus a temp tree holding
// okCount and badCount of each.
func newFailureScanner(t *testing.T, okCount, badCount int) (*Scanner, string) {
	t.Helper()
	root := t.TempDir()
	write := func(name string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range okCount {
		write(fmt.Sprintf("ok%d.ok", i))
	}
	for i := range badCount {
		write(fmt.Sprintf("sub/bad%d.bad", i))
	}
	good := &fakeAnalyzer{exts: []string{".ok"}, lang: "ok", sig: "ok-v1",
		nodes: []*model.Node{{ID: "pkg:ok", Name: "ok", Type: model.NodePackage}}}
	bad := &fakeAnalyzer{exts: []string{".bad"}, lang: "bad", sig: "bad-v1",
		err: errors.New("parse error")}
	return New(slog.New(slog.DiscardHandler), good, bad), root
}

// A file the analyzer fails on used to vanish: logged, not counted. Both the
// sequential and the parallel path must now count it and name it relative to
// the root, because a diff reads the missing nodes as removed code.
func TestScan_CountsAnalyzerFailures(t *testing.T) {
	for _, workers := range []int{1, 4} {
		t.Run(fmt.Sprintf("workers=%d", workers), func(t *testing.T) {
			s, root := newFailureScanner(t, 3, 2)
			result, err := s.ScanWithOptions(context.Background(), root, ScanOptions{Workers: workers})
			if err != nil {
				t.Fatalf("scan failed: %v", err)
			}
			if result.Stats.FilesFailed != 2 {
				t.Errorf("FilesFailed = %d, want 2", result.Stats.FilesFailed)
			}
			if result.Stats.FilesAnalyzed != 3 {
				t.Errorf("FilesAnalyzed = %d, want 3 (failed files must not count as analyzed)", result.Stats.FilesAnalyzed)
			}
			cov := result.Coverage()
			want := []string{"sub/bad0.bad", "sub/bad1.bad"}
			if !slices.Equal(cov.FailedFiles, want) {
				t.Errorf("FailedFiles = %v, want %v (sorted, root-relative)", cov.FailedFiles, want)
			}
			if !cov.Recorded || cov.Truncated {
				t.Errorf("coverage = %+v, want recorded and not truncated", cov)
			}
		})
	}
}

// The list is capped so a repo where a whole language fails cannot bloat
// every response; the count stays exact.
func TestScan_FailedFilesListIsCapped(t *testing.T) {
	s, root := newFailureScanner(t, 0, maxFailedListed+5)
	result, err := s.ScanWithOptions(context.Background(), root, ScanOptions{Workers: 4})
	if err != nil {
		t.Fatalf("scan failed: %v", err)
	}
	if result.Stats.FilesFailed != maxFailedListed+5 {
		t.Errorf("FilesFailed = %d, want %d", result.Stats.FilesFailed, maxFailedListed+5)
	}
	if len(result.Stats.FailedFiles) != maxFailedListed {
		t.Errorf("len(FailedFiles) = %d, want cap %d", len(result.Stats.FailedFiles), maxFailedListed)
	}
}
