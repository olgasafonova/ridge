package tools

import (
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// makeScanResult returns a full-detail scan result with the given number of
// nodes and edges.
func makeScanResult(nodes, edges int) *ArchScanResult {
	res := &ArchScanResult{}
	for i := 0; i < nodes; i++ {
		res.Nodes = append(res.Nodes, &model.Node{ID: "n"})
	}
	for i := 0; i < edges; i++ {
		res.Edges = append(res.Edges, &model.Edge{Source: "a", Target: "b"})
	}
	return res
}

// TestClipFullDetail covers the HG-2 emit-side cap on arch_scan detail="full":
// node/edge slices are bounded and Truncated is flagged when anything is dropped.
func TestClipFullDetail(t *testing.T) {
	tests := []struct {
		name                 string
		nodes, edges, limit  int
		wantNodes, wantEdges int
		wantTruncated        bool
	}{
		{"default cap clips and flags truncated", maxFullDetailNodes + 50, maxFullDetailNodes + 10, 0, maxFullDetailNodes, maxFullDetailNodes, true},
		{"under cap leaves slices intact and does not flag", 10, 5, 0, 10, 5, false},
		{"explicit limit overrides default", 20, 20, 5, 5, 5, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := makeScanResult(tt.nodes, tt.edges)
			clipFullDetail(res, tt.limit)
			if len(res.Nodes) != tt.wantNodes || len(res.Edges) != tt.wantEdges {
				t.Errorf("want %d nodes / %d edges, got %d nodes / %d edges", tt.wantNodes, tt.wantEdges, len(res.Nodes), len(res.Edges))
			}
			if res.Truncated != tt.wantTruncated {
				t.Errorf("Truncated = %v, want %v", res.Truncated, tt.wantTruncated)
			}
		})
	}
}
