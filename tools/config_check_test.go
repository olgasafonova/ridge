package tools

import (
	"strings"
	"testing"
	"time"
)

// The caller sets no deadline here, so only the limit itself can stop the check.
func TestCheckConfigFiles_StopsAtItsOwnLimit(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	report := h.checkConfigFiles(t.Context(), writeFivePackages(t), time.Nanosecond)
	if len(report.Unchecked) != 1 || report.Unchecked[0].Reason != configCutReason {
		t.Errorf("unchecked = %v; want the check that ran out of time", report.Unchecked)
	}
}

// The search for go.mod and tsconfig.json files walks the whole tree, so it has
// to stop at the time limit too. The first call puts a complete scan in the
// cache. In the second call only the search can be cut, and a clean result must
// not hide that.
func TestArchValidate_SaysWhenTheConfigCheckWasCut(t *testing.T) {
	h := NewHandlerRegistry(testLogger())
	args := ArchValidateArgs{Path: writeFivePackages(t)}
	complete, err := h.archValidate(t.Context(), args)
	failOn(t, err)
	if len(complete.Unchecked) != 0 {
		t.Fatalf("nothing was cut, but unchecked = %v", complete.Unchecked)
	}

	res, err := h.archValidate(timeIsUp(t), args)
	failOn(t, err)
	if len(res.Unchecked) != 1 || !strings.Contains(res.Unchecked[0], "stopped at timeout_secs") {
		t.Fatalf("unchecked = %v; want the config check that was cut", res.Unchecked)
	}
	if !strings.HasPrefix(res.Unchecked[0], "config_files: ") {
		t.Errorf("unchecked does not name the check: %q", res.Unchecked[0])
	}
	if !strings.Contains(res.Summary, "1 check did not run") {
		t.Errorf("the summary does not say that a check did not run: %q", res.Summary)
	}
}
