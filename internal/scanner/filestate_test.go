package scanner

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olgasafonova/ridge/internal/model"
)

func TestDetectChanges_NewFiles(t *testing.T) {
	state := NewScanState("/tmp/test")

	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")
	f2 := writeTestFile(t, dir, "b.go", "package b")

	cs, err := state.DetectChanges([]string{f1, f2})
	if err != nil {
		t.Fatal(err)
	}

	if len(cs.Added) != 2 {
		t.Errorf("expected 2 added, got %d", len(cs.Added))
	}
	if len(cs.Unchanged)+len(cs.Modified)+len(cs.Deleted) != 0 {
		t.Errorf("unexpected non-empty sets: unchanged=%d modified=%d deleted=%d",
			len(cs.Unchanged), len(cs.Modified), len(cs.Deleted))
	}
}

func TestDetectChanges_UnchangedFiles(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")

	state := NewScanState(dir)
	if err := state.UpdateFile(f1, "test-sig", nil, nil); err != nil {
		t.Fatal(err)
	}

	cs, err := state.DetectChanges([]string{f1})
	if err != nil {
		t.Fatal(err)
	}

	if len(cs.Unchanged) != 1 {
		t.Errorf("expected 1 unchanged, got %d", len(cs.Unchanged))
	}
	if len(cs.Added) != 0 || len(cs.Modified) != 0 {
		t.Errorf("unexpected: added=%d modified=%d", len(cs.Added), len(cs.Modified))
	}
}

func TestDetectChanges_ModifiedContent(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")

	state := NewScanState(dir)
	if err := state.UpdateFile(f1, "test-sig", nil, nil); err != nil {
		t.Fatal(err)
	}

	// Modify the file content
	time.Sleep(10 * time.Millisecond) // ensure mtime changes
	if err := os.WriteFile(f1, []byte("package a\n// modified"), 0644); err != nil {
		t.Fatal(err)
	}

	cs, err := state.DetectChanges([]string{f1})
	if err != nil {
		t.Fatal(err)
	}

	if len(cs.Modified) != 1 {
		t.Errorf("expected 1 modified, got %d", len(cs.Modified))
	}
}

func TestDetectChanges_TouchedButSameContent(t *testing.T) {
	dir := t.TempDir()
	content := "package a"
	f1 := writeTestFile(t, dir, "a.go", content)

	state := NewScanState(dir)
	if err := state.UpdateFile(f1, "test-sig", nil, nil); err != nil {
		t.Fatal(err)
	}

	// Touch the file (change mtime, same content)
	time.Sleep(10 * time.Millisecond)
	now := time.Now()
	if err := os.Chtimes(f1, now, now); err != nil {
		t.Fatal(err)
	}

	cs, err := state.DetectChanges([]string{f1})
	if err != nil {
		t.Fatal(err)
	}

	if len(cs.Unchanged) != 1 {
		t.Errorf("expected 1 unchanged (touch with same content), got unchanged=%d modified=%d",
			len(cs.Unchanged), len(cs.Modified))
	}
}

func TestDetectChanges_DeletedFiles(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")

	state := NewScanState(dir)
	if err := state.UpdateFile(f1, "test-sig", nil, nil); err != nil {
		t.Fatal(err)
	}

	// Detect with empty walked set = f1 was deleted
	cs, err := state.DetectChanges(nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(cs.Deleted) != 1 {
		t.Errorf("expected 1 deleted, got %d", len(cs.Deleted))
	}
}

func TestUpdateFile_StoresNodesAndEdges(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")

	state := NewScanState(dir)
	nodes := []*model.Node{{ID: "n1", Name: "TestNode", Type: model.NodePackage}}
	edges := []*model.Edge{{Source: "n1", Target: "n2", Type: model.EdgeDependency}}

	if err := state.UpdateFile(f1, "test-sig", nodes, edges); err != nil {
		t.Fatal(err)
	}

	gotSig, gotNodes, gotEdges, ok := state.CachedResult(f1)
	if !ok {
		t.Fatal("CachedResult returned false")
	}
	if gotSig != "test-sig" {
		t.Errorf("expected signature %q, got %q", "test-sig", gotSig)
	}
	if len(gotNodes) != 1 || gotNodes[0].ID != "n1" {
		t.Errorf("unexpected nodes: %+v", gotNodes)
	}
	if len(gotEdges) != 1 || gotEdges[0].Source != "n1" {
		t.Errorf("unexpected edges: %+v", gotEdges)
	}
}

func TestRemoveFile(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")

	state := NewScanState(dir)
	_ = state.UpdateFile(f1, "test-sig", nil, nil)

	state.RemoveFile(f1)
	_, _, _, ok := state.CachedResult(f1)
	if ok {
		t.Error("expected CachedResult to return false after RemoveFile")
	}
}

func TestUpdateFile_StoresAnalyzerSignature(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "package a")

	state := NewScanState(dir)
	if err := state.UpdateFile(f1, "go-v3", nil, nil); err != nil {
		t.Fatal(err)
	}

	entry := state.Files[f1]
	if entry == nil {
		t.Fatal("expected entry for f1")
	}
	if entry.AnalyzerSignature != "go-v3" {
		t.Errorf("expected AnalyzerSignature %q, got %q", "go-v3", entry.AnalyzerSignature)
	}
}

// classifyRun is one classifyUnchanged call on a single cached Go file.
type classifyRun struct {
	path      string
	toAnalyze []fileWork
	cached    []analyzeResult
	stats     *ScanStats
}

// classifyCachedGoFile caches a.go under storedSig, then classifies it as
// unchanged while the Go analyzer reports currentSig.
func classifyCachedGoFile(t *testing.T, storedSig, currentSig string) classifyRun {
	t.Helper()
	dir := t.TempDir()
	run := classifyRun{path: writeTestFile(t, dir, "a.go", "package a"), stats: &ScanStats{}}

	state := NewScanState(dir)
	if err := state.UpdateFile(run.path, storedSig, nil, nil); err != nil {
		t.Fatal(err)
	}

	sigByExt := map[string]string{".go": currentSig}
	extByPath := map[string]string{run.path: ".go"}
	run.toAnalyze, run.cached = classifyUnchanged(classifyContext{state: state, extByPath: extByPath, sigByExt: sigByExt, stats: run.stats}, []string{run.path})
	return run
}

// requireCacheStats checks the invalidated and cached file counters.
func requireCacheStats(t *testing.T, stats *ScanStats, invalidated, cached int) {
	t.Helper()
	if stats.FilesInvalidated != invalidated {
		t.Errorf("expected FilesInvalidated=%d, got %d", invalidated, stats.FilesInvalidated)
	}
	if stats.FilesCached != cached {
		t.Errorf("expected FilesCached=%d, got %d", cached, stats.FilesCached)
	}
}

func TestClassifyUnchanged_SignatureInvalidation(t *testing.T) {
	// Simulate analyzer being upgraded: sigByExt now reports "go-v2".
	run := classifyCachedGoFile(t, "go-v1", "go-v2")

	if len(run.cached) != 0 {
		t.Errorf("expected 0 cached results (signature mismatch), got %d", len(run.cached))
	}
	if len(run.toAnalyze) != 1 {
		t.Fatalf("expected 1 file to re-analyze, got %d", len(run.toAnalyze))
	}
	if run.toAnalyze[0].path != run.path {
		t.Errorf("expected %s in toAnalyze, got %s", run.path, run.toAnalyze[0].path)
	}
	requireCacheStats(t, run.stats, 1, 0)
}

func TestClassifyUnchanged_SignatureMatch(t *testing.T) {
	run := classifyCachedGoFile(t, "go-v1", "go-v1")

	if len(run.toAnalyze) != 0 {
		t.Errorf("expected 0 files to re-analyze (signature match), got %d", len(run.toAnalyze))
	}
	if len(run.cached) != 1 {
		t.Fatalf("expected 1 cached result, got %d", len(run.cached))
	}
	if run.cached[0].ext != ".go" {
		t.Errorf("expected cached ext .go, got %q", run.cached[0].ext)
	}
	requireCacheStats(t, run.stats, 0, 1)
}

func TestClassifyUnchanged_LegacyEntryInvalidates(t *testing.T) {
	// Pre-v2 state files have empty AnalyzerSignature. Any current analyzer
	// signature is non-empty, so the mismatch triggers a one-time re-analysis.
	run := classifyCachedGoFile(t, "", "go-v1")

	if len(run.cached) != 0 {
		t.Errorf("expected legacy entry to invalidate, got %d cached", len(run.cached))
	}
	if len(run.toAnalyze) != 1 {
		t.Errorf("expected 1 file to re-analyze, got %d", len(run.toAnalyze))
	}
	if run.stats.FilesInvalidated != 1 {
		t.Errorf("expected FilesInvalidated=1, got %d", run.stats.FilesInvalidated)
	}
}

func TestHashFile(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTestFile(t, dir, "a.go", "hello")
	f2 := writeTestFile(t, dir, "b.go", "hello")
	f3 := writeTestFile(t, dir, "c.go", "world")

	h1, _ := hashFile(f1)
	h2, _ := hashFile(f2)
	h3, _ := hashFile(f3)

	if h1 != h2 {
		t.Error("same content should have same hash")
	}
	if h1 == h3 {
		t.Error("different content should have different hash")
	}
	if len(h1) != 64 {
		t.Errorf("expected 64-char hex hash, got %d chars", len(h1))
	}
}

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}
