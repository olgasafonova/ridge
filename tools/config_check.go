package tools

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/olgasafonova/ridge/internal/detector"
)

// configCutReason says why the check of the config files is incomplete.
const configCutReason = "the search for config files stopped at timeout_secs, before it reached every folder"

// checkConfigFiles checks the go.mod and tsconfig.json files under path, for at
// most limit. When it does not get to the end, the report keeps the findings so
// far and lists the check as unchecked, so a clean result does not hide that.
func (h *HandlerRegistry) checkConfigFiles(ctx context.Context, path string, limit time.Duration) detector.ValidationReport {
	report, err := h.searchConfigFiles(ctx, path, limit)
	if err == nil {
		return report
	}
	reason := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		reason = configCutReason
	}
	report.Unchecked = append(report.Unchecked, detector.Unchecked{
		Check: "config_files", Subject: "go.mod, tsconfig.json", Reason: reason,
	})
	return report
}

// searchConfigFiles is the part of checkConfigFiles that walks the tree. It runs
// in its own goroutine, out of reach of the recovery around the handler, so it
// recovers from a panic itself.
func (h *HandlerRegistry) searchConfigFiles(ctx context.Context, path string, limit time.Duration) (report detector.ValidationReport, err error) {
	defer h.recoverPanic("config file check", &err)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	root, err := filepath.Abs(path)
	if err != nil {
		return report, err
	}
	return detector.CheckEnvironmentReport(ctx, root)
}
