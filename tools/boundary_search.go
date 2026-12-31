package tools

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/olgasafonova/ridge/internal/detector"
	"github.com/olgasafonova/ridge/internal/model"
)

// searchCutReason says why a result has no topology.
const searchCutReason = "the search for service boundaries stopped at timeout_secs"

// searchLimitWarning is the text a result carries when the search for service
// boundaries ran out of time. skip_dirs is no help here: the search ignores it.
const searchLimitWarning = "The search for service boundaries stopped at timeout_secs, so the topology is not known. Raise timeout_secs, or point path at a smaller folder."

// boundaryScan is a scanned graph with the service boundaries of the same tree.
type boundaryScan struct {
	graph      *model.ArchGraph         // nil when scanErr is set
	boundaries *detector.BoundaryResult // nil when the search ran out of time
	partial    PartialScan              // names each part that was cut
	scanErr    error
}

// scanAndSearch scans path and searches it for service boundaries, side by
// side. Each has the whole time limit, so the call ends within that limit. One
// after the other, a slow scan would leave no time for the search, or a slow
// search would put a scan in the cache that was cut before its own limit.
func (h *HandlerRegistry) scanAndSearch(ctx context.Context, path, alias string, sc ScanControl) (*boundaryScan, error) {
	var (
		res       boundaryScan
		searchErr error
		wg        sync.WaitGroup
	)
	wg.Go(func() {
		res.boundaries, searchErr = h.searchBoundaries(ctx, path, sc.toScanOptions().Timeout)
	})
	res.graph, res.partial, res.scanErr = h.scanPath(ctx, path, alias, sc)
	wg.Wait()

	switch {
	case errors.Is(searchErr, context.DeadlineExceeded):
		res.partial = res.partial.withWarning(searchLimitWarning)
	case searchErr != nil:
		return nil, fmt.Errorf("detecting boundaries: %w", searchErr)
	}
	return &res, nil
}

// searchBoundaries searches path for service boundaries, for at most limit. It
// runs in its own goroutine, out of reach of the recovery around the handler,
// so it recovers from a panic itself.
func (h *HandlerRegistry) searchBoundaries(ctx context.Context, path string, limit time.Duration) (found *detector.BoundaryResult, err error) {
	defer h.recoverPanic("search for service boundaries", &err)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return detector.DetectBoundariesContext(ctx, path)
}
