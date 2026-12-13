package detector

import (
	"strings"

	"github.com/olgasafonova/ridge/internal/model"
)

const maxTraceDepth = 20

// terminalNodeTypes are node types where a trace naturally terminates.
var terminalNodeTypes = map[model.NodeType]bool{
	model.NodeDatabase:    true,
	model.NodeQueue:       true,
	model.NodeCache:       true,
	model.NodeExternalAPI: true,
}

// traceWalker carries the per-walk state for one ComputeTraces invocation so
// the recursive DFS doesn't need to thread every input through its signature.
type traceWalker struct {
	graph  *model.ArchGraph
	adj    map[string][]*model.Edge
	seen   map[string]bool
	traces []model.ProcessTrace
}

// dfsFrame is the per-recursion-step state for the trace DFS. Bundling these
// keeps dfs/visitEdge under the function-argument threshold.
type dfsFrame struct {
	chain     []string
	edgeTypes []string
	minConf   float64
	visited   map[string]bool
}

// extend returns a frame with edge e appended and conf as its confidence.
func (f dfsFrame) extend(e *model.Edge, conf float64) dfsFrame {
	return dfsFrame{
		chain:     append(f.chain, e.Target),
		edgeTypes: append(f.edgeTypes, string(e.Type)),
		minConf:   conf,
		visited:   f.visited,
	}
}

// tip returns the ID of the node the chain has reached.
func (f dfsFrame) tip() string {
	return f.chain[len(f.chain)-1]
}

// ComputeTraces builds process traces from endpoint nodes through the resolved
// edge graph to terminal nodes (databases, queues, caches, external APIs) or
// leaf nodes with no outgoing edges. Traces with identical chains are deduplicated.
func ComputeTraces(graph *model.ArchGraph) []model.ProcessTrace {
	w := &traceWalker{
		graph: graph,
		adj:   buildAdjacency(graph.ResolvedEdges()),
		seen:  make(map[string]bool),
	}
	for _, ep := range graph.NodesByType(model.NodeEndpoint) {
		w.dfs(dfsFrame{
			chain:   []string{ep.ID},
			minConf: 1.0,
			visited: map[string]bool{ep.ID: true},
		})
	}
	if w.traces == nil {
		return []model.ProcessTrace{}
	}
	return w.traces
}

// buildAdjacency groups edges by source node ID.
func buildAdjacency(edges []*model.Edge) map[string][]*model.Edge {
	adj := make(map[string][]*model.Edge)
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], e)
	}
	return adj
}

// dfs walks outgoing edges from the chain's tip, recording a trace whenever
// the chain reaches a leaf (no outgoing edges) or a terminal node type.
func (w *traceWalker) dfs(f dfsFrame) {
	if len(f.chain) > maxTraceDepth {
		return
	}
	outgoing := w.adj[f.tip()]
	if len(outgoing) == 0 {
		w.recordLeaf(f)
		return
	}
	for _, e := range outgoing {
		w.visitEdge(e, f)
	}
}

// visitEdge extends the chain by one edge and either records a terminal trace
// or recurses, depending on the target node's type.
func (w *traceWalker) visitEdge(e *model.Edge, f dfsFrame) {
	if f.visited[e.Target] {
		return
	}
	conf := f.minConf
	if e.Confidence > 0 && e.Confidence < conf {
		conf = e.Confidence
	}
	next := f.extend(e, conf)

	if w.isTerminalTarget(e) {
		w.appendUnique(next)
		return
	}
	f.visited[e.Target] = true
	w.dfs(next)
	delete(f.visited, e.Target)
}

// isTerminalTarget reports whether the type of e's target node ends a trace.
func (w *traceWalker) isTerminalTarget(e *model.Edge) bool {
	n := w.graph.GetNode(e.Target)
	return n != nil && terminalNodeTypes[n.Type]
}

// recordLeaf appends a trace ending at a leaf node (no outgoing edges).
// Only records if the chain has at least two nodes.
func (w *traceWalker) recordLeaf(f dfsFrame) {
	if len(f.chain) < 2 {
		return
	}
	w.appendUnique(f)
}

// appendUnique adds a trace ending at the chain's tip, a leaf or a terminal
// node (database, queue, …), if its chain key hasn't been recorded yet.
func (w *traceWalker) appendUnique(f dfsFrame) {
	key := strings.Join(f.chain, "|")
	if w.seen[key] {
		return
	}
	w.seen[key] = true
	w.traces = append(w.traces, model.ProcessTrace{
		EntryPoint: f.chain[0],
		Chain:      copySlice(f.chain),
		EdgeTypes:  copySlice(f.edgeTypes),
		Terminal:   f.tip(),
		Confidence: f.minConf,
	})
}

func copySlice(s []string) []string {
	c := make([]string, len(s))
	copy(c, s)
	return c
}
