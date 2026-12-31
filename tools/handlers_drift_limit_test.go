package tools

import (
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// The limit of five files fits the first commit and not the second, so the
// order of the refs decides which side is cut.
func TestArchDriftTools_MarkADiffFromACutScan(t *testing.T) {
	repo := repoGrowingToSixPackages(t)
	first := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD~1"))
	const baseCut, headCut = "base scan was truncated by a limit", "compare scan was truncated by a limit"

	tests := []struct {
		name        string
		base, head  string
		maxFiles    int
		wantReasons string
	}{
		{"base cut", "HEAD", first, 5, baseCut},
		{"head cut", first, "HEAD", 5, headCut},
		{"both cut", first, "HEAD", 2, baseCut + "; " + headCut},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := NewHandlerRegistry(testLogger()).archDriftExplain(t.Context(), ArchDriftExplainArgs{
				Path: repo, BaseRef: tt.base, HeadRef: tt.head, ScanControl: ScanControl{MaxFiles: tt.maxFiles},
			})
			if err != nil {
				t.Fatalf("a cut scan should still give a diff: %v", err)
			}
			assertNotComparableBecause(t, res.Report, tt.wantReasons)
			assertSaysNotComparable(t, res.Report.Summary, "Not directly comparable")
			assertSaysNotComparable(t, res.Narrative, "Read this with care")
			assertBothSidesScanned(t, res.Report)
		})
	}
}

// assertSaysNotComparable fails unless text opens with the caveat, so a client
// that reads only the text still gets it.
func assertSaysNotComparable(t *testing.T, text, caveat string) {
	t.Helper()
	if !strings.HasPrefix(text, caveat) {
		t.Errorf("want text that opens with %q, got %q", caveat, text)
	}
}

func assertBothSidesScanned(t *testing.T, report *model.DiffReport) {
	t.Helper()
	if report.Coverage.Base.FilesAnalyzed == 0 || report.Coverage.Compare.FilesAnalyzed == 0 {
		t.Errorf("the scanned part is lost: %+v", report.Coverage)
	}
}
