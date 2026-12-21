package render

import (
	"os"
	"strings"
	"testing"
)

// TestReducesEdgesMatchesRenderers checks ReducesEdges against the renderer
// sources: each format's file (<format>.go) calls vg.TransitiveReduce() exactly
// when ReducesEdges says that format drops implied edges.
func TestReducesEdgesMatchesRenderers(t *testing.T) {
	formats := []Format{
		FormatMermaid, FormatPlantUML, FormatC4, FormatStructurizr, FormatJSON,
		FormatDrawIO, FormatExcalidraw, FormatHTML, FormatForceGraph,
	}
	for _, format := range formats {
		src, err := os.ReadFile(string(format) + ".go")
		if err != nil {
			t.Fatalf("reading renderer for %s: %v", format, err)
		}
		calls := strings.Contains(string(src), "vg.TransitiveReduce()")
		if got := ReducesEdges(Options{Format: format}); got != calls {
			t.Errorf("ReducesEdges(%s) = %v, but %s.go calls TransitiveReduce: %v", format, got, format, calls)
		}
	}
}

func TestReducesEdges_GroupedGraphKeepsEdges(t *testing.T) {
	if ReducesEdges(Options{Format: FormatMermaid, GroupDepth: 2}) {
		t.Error("ReducesEdges with GroupDepth 2 = true, want false: folder-grouped graphs keep every edge")
	}
}
