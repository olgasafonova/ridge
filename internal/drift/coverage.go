package drift

import (
	"fmt"
	"slices"
	"strings"

	"github.com/olgasafonova/ridge/internal/model"
)

// AttachCoverage records both sides' scan coverage on report and decides
// whether the diff is directly comparable. When it is not, the summary opens
// with the reasons, so a reader who sees only the summary still learns that a
// removed node may be a file that failed to parse rather than deleted code.
func AttachCoverage(report *model.DiffReport, base, compare model.ScanCoverage) {
	reasons := coverageReasons(base, compare)
	report.Coverage = &model.DiffCoverage{
		Base:       base,
		Compare:    compare,
		Comparable: len(reasons) == 0,
		Reasons:    reasons,
	}
	if len(reasons) > 0 {
		report.Summary = fmt.Sprintf("Not directly comparable (%s). %s",
			strings.Join(reasons, "; "), report.Summary)
	}
}

// coverageReasons lists every cause that makes the two scans not directly
// comparable. Empty means the diff reflects the code alone.
func coverageReasons(base, compare model.ScanCoverage) []string {
	var reasons []string
	for _, side := range []struct {
		name string
		cov  model.ScanCoverage
	}{{"base", base}, {"compare", compare}} {
		switch {
		case !side.cov.Recorded:
			reasons = append(reasons, side.name+" scan coverage was not recorded")
		case side.cov.Truncated:
			reasons = append(reasons, side.name+" scan was truncated by a limit")
		}
	}
	if reason := failureReason(base, compare); reason != "" {
		reasons = append(reasons, reason)
	}
	return reasons
}

// failureReason names a mismatch in failed files, or returns "" when there
// is none. An unrecorded side has no failure list to compare; its own
// reason already covers it.
func failureReason(base, compare model.ScanCoverage) string {
	if !base.Recorded || !compare.Recorded {
		return ""
	}
	if sameFailures(base, compare) {
		return ""
	}
	return fmt.Sprintf("different files failed to parse (base %d, compare %d)",
		base.FilesFailed, compare.FilesFailed)
}

// sameFailures reports whether both sides failed on exactly the same files.
// The same file failing on both sides hides it from both graphs equally, so
// the diff stays valid for everything else. When either list hit its cap the
// full sets are unknown, so the answer is no.
func sameFailures(base, compare model.ScanCoverage) bool {
	if base.FilesFailed != compare.FilesFailed {
		return false
	}
	if base.FilesFailed != len(base.FailedFiles) || compare.FilesFailed != len(compare.FailedFiles) {
		return false
	}
	return slices.Equal(base.FailedFiles, compare.FailedFiles)
}

// Explain is Narrate with a leading caveat when the two scans are not
// directly comparable. It applies to an empty diff too: "no structural
// change" from scans that saw different files is not a clean result.
func Explain(report *model.DiffReport) string {
	narrative := Narrate(report)
	if !report.NotComparable() {
		return narrative
	}
	return fmt.Sprintf("Read this with care: the two scans are not directly comparable (%s), so the result may reflect what each scan saw rather than the code. %s",
		strings.Join(report.Coverage.Reasons, "; "), narrative)
}
