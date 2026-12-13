package detector

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/olgasafonova/ridge/internal/model"
)

// chainGraph links an endpoint through n packages, each a dependency of the
// one before; the last package has no outgoing edges.
func chainGraph(n int) *model.ArchGraph {
	g := model.NewGraph("/tmp")
	g.AddNode(&model.Node{ID: "endpoint:e", Name: "GET /", Type: model.NodeEndpoint})
	prev := "endpoint:e"
	for i := range n {
		id := fmt.Sprintf("pkg:p%d", i)
		g.AddNode(&model.Node{ID: id, Type: model.NodePackage})
		g.AddEdge(&model.Edge{Source: prev, Target: id, Type: model.EdgeDependency, Confidence: 0.9 - float64(i)/10})
		prev = id
	}
	return g
}

// A chain that ends at a node with no outgoing edges is recorded with that
// node as the terminal.
func TestComputeTraces_LeafTerminal(t *testing.T) {
	want := []model.ProcessTrace{{
		EntryPoint: "endpoint:e",
		Chain:      []string{"endpoint:e", "pkg:p0", "pkg:p1"},
		EdgeTypes:  []string{"dependency", "dependency"},
		Terminal:   "pkg:p1",
		Confidence: 0.8,
	}}
	if got := ComputeTraces(chainGraph(2)); !reflect.DeepEqual(got, want) {
		t.Errorf("ComputeTraces:\n got:  %+v\n want: %+v", got, want)
	}
}

// An endpoint with no outgoing edges, and a chain longer than maxTraceDepth,
// both yield no trace.
func TestComputeTraces_NoTrace(t *testing.T) {
	for name, g := range map[string]*model.ArchGraph{
		"lone endpoint":        chainGraph(0),
		"chain past the limit": chainGraph(maxTraceDepth + 2),
	} {
		if got := ComputeTraces(g); len(got) != 0 {
			t.Errorf("%s: want no traces, got %+v", name, got)
		}
	}
}

// A dependent without a Name is listed under its ID.
func TestComputeBlastRadius_UnnamedDependentUsesID(t *testing.T) {
	g := model.NewGraph("/tmp")
	g.AddNode(&model.Node{ID: "pkg:core", Name: "core", Type: model.NodePackage})
	g.AddNode(&model.Node{ID: "pkg:user", Type: model.NodePackage})
	g.AddEdge(&model.Edge{Source: "pkg:user", Target: "pkg:core", Type: model.EdgeDependency})

	want := BlastRadiusResult{
		TargetID: "pkg:core",
		Direct:   1,
		Total:    1,
		Dependents: []BlastRadiusEntry{
			{NodeID: "pkg:user", NodeName: "pkg:user", Depth: 1, PathBack: []string{"pkg:user", "pkg:core"}},
		},
	}
	if got := ComputeBlastRadius(g, "pkg:core", 0); !reflect.DeepEqual(got, want) {
		t.Errorf("ComputeBlastRadius:\n got:  %+v\n want: %+v", got, want)
	}
}
