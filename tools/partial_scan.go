package tools

import (
	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// scanLimitWarning is the text a result carries when its scan was cut short.
const scanLimitWarning = "The scan stopped at a limit (max_files, max_nodes or timeout_secs), so this result covers only part of the codebase. Raise the limit, or leave folders out with skip_dirs."

// PartialScan is embedded in the results that are computed from a scanned
// graph. Both fields are left out of the JSON when nothing was cut. Coverage
// describes the scan, so a warning without it is about another part, such as the
// search for service boundaries.
type PartialScan struct {
	ScanWarning string              `json:"scan_warning,omitempty"`
	Coverage    *model.ScanCoverage `json:"coverage,omitempty"`
}

// partialScan reports whether scanned stopped at a limit. It reads the flag on
// the result rather than ErrLimitReached, because a cached scan returns no error.
func partialScan(scanned *scanner.ScanResult) PartialScan {
	if !scanned.Truncated {
		return PartialScan{}
	}
	coverage := scanned.Coverage()
	return PartialScan{ScanWarning: scanLimitWarning, Coverage: &coverage}
}

// withWarning returns p with text added after any warning it already carries.
func (p PartialScan) withWarning(text string) PartialScan {
	if p.ScanWarning != "" {
		text = p.ScanWarning + " " + text
	}
	p.ScanWarning = text
	return p
}
