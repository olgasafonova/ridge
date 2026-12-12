package drift

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

const emptySummary = "No architectural changes detected."

func covered(failed ...string) model.ScanCoverage {
	return model.ScanCoverage{Recorded: true, FilesAnalyzed: 10, FilesFailed: len(failed), FailedFiles: failed}
}

func attached(base, compare model.ScanCoverage) *model.DiffReport {
	report := &model.DiffReport{Summary: emptySummary, Changes: []model.DiffEntry{}}
	AttachCoverage(report, base, compare)
	return report
}

func TestAttachCoverage_Comparable(t *testing.T) {
	tests := map[string][2]model.ScanCoverage{
		"both clean":                    {covered(), covered()},
		"same file fails on both sides": {covered("a.go"), covered("a.go")},
	}
	for name, sides := range tests {
		t.Run(name, func(t *testing.T) {
			report := attached(sides[0], sides[1])
			if report.NotComparable() {
				t.Fatalf("want comparable, got reasons %v", report.Coverage.Reasons)
			}
			if report.Summary != emptySummary {
				t.Errorf("a comparable summary must not change, got %q", report.Summary)
			}
		})
	}
}

func TestAttachCoverage_NotComparable(t *testing.T) {
	truncated := covered()
	truncated.Truncated = true
	capped := covered("a.go")
	capped.FilesFailed = 80 // more failures than the list holds

	tests := []struct {
		name          string
		base, compare model.ScanCoverage
		wantReason    string
	}{
		{"file parses on base, fails on compare", covered(), covered("a.go"), "different files failed to parse (base 0, compare 1)"},
		{"different files fail", covered("a.go"), covered("b.go"), "different files failed to parse"},
		{"capped lists cannot be compared", capped, capped, "different files failed to parse"},
		{"compare truncated", covered(), truncated, "compare scan was truncated by a limit"},
		{"baseline not recorded", model.ScanCoverage{}, covered(), "base scan coverage was not recorded"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertNotComparable(t, attached(tc.base, tc.compare), tc.wantReason)
		})
	}
}

// assertNotComparable checks the verdict, the named reason, and that the
// summary leads with the caveat.
func assertNotComparable(t *testing.T, report *model.DiffReport, wantReason string) {
	t.Helper()
	if !report.NotComparable() {
		t.Fatalf("want not comparable, got coverage %+v", report.Coverage)
	}
	if joined := strings.Join(report.Coverage.Reasons, "; "); !strings.Contains(joined, wantReason) {
		t.Errorf("reasons %q lack %q", joined, wantReason)
	}
	if !strings.HasPrefix(report.Summary, "Not directly comparable (") {
		t.Errorf("summary must lead with the caveat, got %q", report.Summary)
	}
}

// "No structural change" from scans that saw different files is the case the
// caveat exists for: an empty diff must still carry it.
func TestExplain_LeadsWithCoverageCaveat(t *testing.T) {
	report := attached(covered(), covered("a.go"))
	report.BaseRef, report.CompareRef = "v1", "v2"
	got := Explain(report)
	if !strings.HasPrefix(got, "Read this with care: the two scans are not directly comparable") {
		t.Errorf("narrative must open with the caveat, got %q", got)
	}
	if !strings.Contains(got, "No structural change between v1 and v2.") {
		t.Errorf("narrative lost the change sentence: %q", got)
	}
}

func TestExplain_ComparableHasNoCaveat(t *testing.T) {
	report := attached(covered(), covered())
	report.BaseRef, report.CompareRef = "v1", "v2"
	if got := Explain(report); got != "No structural change between v1 and v2." {
		t.Errorf("comparable narrative changed: %q", got)
	}
}

// saveAndLoad writes a snapshot with the given coverage and reads it back.
func saveAndLoad(t *testing.T, coverage *model.ScanCoverage) *Snapshot {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "snap.json")
	if _, err := Save(model.NewGraph(dir), file, "label", coverage); err != nil {
		t.Fatal(err)
	}
	snap, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestSnapshot_CoverageRoundTrip(t *testing.T) {
	cov := covered("a.go")
	got := saveAndLoad(t, &cov).BaselineCoverage()
	if !got.Recorded {
		t.Fatal("round-tripped coverage lost Recorded")
	}
	if got.FilesFailed != 1 {
		t.Errorf("FilesFailed = %d, want 1", got.FilesFailed)
	}
}

// A snapshot written before coverage existed has no coverage key.
func TestSnapshot_WithoutCoverageIsNotRecorded(t *testing.T) {
	if saveAndLoad(t, nil).BaselineCoverage().Recorded {
		t.Error("a snapshot without coverage must report it as not recorded")
	}
}
