package model

// DiffSeverity classifies the severity of an architecture change.
type DiffSeverity string

const (
	SeverityNone     DiffSeverity = "none"
	SeverityLow      DiffSeverity = "low"      // Property changes
	SeverityMedium   DiffSeverity = "medium"   // New dependencies
	SeverityHigh     DiffSeverity = "high"     // New/removed services
	SeverityCritical DiffSeverity = "critical" // Circular deps, boundary violations
)

// DiffChangeType describes what kind of change was detected.
type DiffChangeType string

const (
	ChangeAdded    DiffChangeType = "added"
	ChangeRemoved  DiffChangeType = "removed"
	ChangeModified DiffChangeType = "modified"
)

// DiffEntry represents a single architectural change.
type DiffEntry struct {
	ChangeType DiffChangeType `json:"change_type"`
	Severity   DiffSeverity   `json:"severity"`
	Category   string         `json:"category"` // "node" or "edge"
	Subject    string         `json:"subject"`  // Node ID or edge description
	Detail     string         `json:"detail"`
}

// DiffReport summarizes all changes between two architecture graphs.
type DiffReport struct {
	BaseRef     string       `json:"base_ref,omitempty"`
	CompareRef  string       `json:"compare_ref,omitempty"`
	Changes     []DiffEntry  `json:"changes"`
	MaxSeverity DiffSeverity `json:"max_severity"`
	Summary     string       `json:"summary"`
	// Coverage says what each side's scan covered and whether the two are
	// directly comparable. Nil when the caller had no scan to describe.
	Coverage *DiffCoverage `json:"coverage,omitempty"`
}

// NotComparable reports whether coverage was attached and found the two
// scans not directly comparable. A report without coverage says nothing
// either way, so it returns false.
func (r *DiffReport) NotComparable() bool {
	if r == nil || r.Coverage == nil {
		return false
	}
	return !r.Coverage.Comparable
}

// ScanCoverage describes what one side of a diff actually scanned.
type ScanCoverage struct {
	// Recorded is false when no coverage was captured, such as a snapshot
	// written before ridge recorded it. The other fields are then zero.
	Recorded      bool     `json:"recorded"`
	FilesAnalyzed int      `json:"files_analyzed"`
	FilesFailed   int      `json:"files_failed"`
	FailedFiles   []string `json:"failed_files,omitempty"` // sorted, relative to the scan root, capped
	Truncated     bool     `json:"truncated"`
}

// DiffCoverage pairs both sides' coverage with a verdict. Comparable is false
// when a change in the diff could come from the scans rather than the code:
// a side was truncated, a side's coverage is unknown, or different files
// failed to parse on each side. Reasons names each cause.
type DiffCoverage struct {
	Base       ScanCoverage `json:"base"`
	Compare    ScanCoverage `json:"compare"`
	Comparable bool         `json:"comparable"`
	Reasons    []string     `json:"reasons,omitempty"`
}

// HasChanges returns true if any changes were detected.
func (r *DiffReport) HasChanges() bool {
	return len(r.Changes) > 0
}

// ChangesByType returns changes filtered by change type.
func (r *DiffReport) ChangesByType(ct DiffChangeType) []DiffEntry {
	var result []DiffEntry
	for _, c := range r.Changes {
		if c.ChangeType == ct {
			result = append(result, c)
		}
	}
	return result
}

// ChangesBySeverity returns changes at or above the given severity.
func (r *DiffReport) ChangesBySeverity(minSeverity DiffSeverity) []DiffEntry {
	severityOrder := map[DiffSeverity]int{
		SeverityNone:     0,
		SeverityLow:      1,
		SeverityMedium:   2,
		SeverityHigh:     3,
		SeverityCritical: 4,
	}
	minLevel := severityOrder[minSeverity]

	var result []DiffEntry
	for _, c := range r.Changes {
		if severityOrder[c.Severity] >= minLevel {
			result = append(result, c)
		}
	}
	return result
}
