// Package markdown provides markdown analysis for architecture graphs.
// Each .md file becomes a NodeNote; wiki-links and relative markdown links become EdgeDependency edges.
package markdown

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/olgasafonova/ridge/internal/model"
	"github.com/olgasafonova/ridge/internal/scanner"
)

// Analyzer implements the scanner.Analyzer interface for markdown files.
type Analyzer struct{}

// New creates a markdown analyzer.
func New() *Analyzer {
	return &Analyzer{}
}

// Extensions returns markdown file extensions.
func (a *Analyzer) Extensions() []string {
	return []string{".md", ".markdown"}
}

// Language returns "markdown".
func (a *Analyzer) Language() string {
	return "markdown"
}

// Clone returns an independent copy. The markdown analyzer is stateless.
func (a *Analyzer) Clone() scanner.Analyzer {
	return New()
}

// mdAnalyzerVersion is the cache-invalidation key for this analyzer. Bump it
// when emitted Nodes/Edges change shape or when link-extraction logic changes.
const mdAnalyzerVersion = "md-v1"

// Signature returns the analyzer's behavior version used for cache invalidation.
func (a *Analyzer) Signature() string {
	return mdAnalyzerVersion
}

var (
	// Wiki-link: [[target]] or [[target|display]] or [[target#section]] or [[target#section|display]].
	// Captures the full inside content; we split on # and | downstream.
	wikiLinkRe = regexp.MustCompile(`\[\[([^\[\]\n]+?)\]\]`)

	// Standard markdown link: [text](target) — target stops at whitespace or close paren.
	// Title attribute "..." after target is tolerated by the trailing optional group.
	mdLinkRe = regexp.MustCompile(`\[([^\]\n]*)\]\(([^\s)]+)(?:\s+"[^"]*")?\)`)

	// Fenced code block: ``` or ~~~ on its own line, possibly with a language tag.
	fenceOpenRe = regexp.MustCompile("(?m)^[ \\t]*(```+|~~~+)[^\\n]*$")

	// nonRelativeMarkdownPrefixes are link prefixes that mean "not a relative
	// markdown file" — external schemes and special protocols.
	nonRelativeMarkdownPrefixes = []string{"mailto:", "tel:"}
)

// maxFileBytes caps how much of any one markdown file we read. Vaults
// occasionally contain pasted full-text articles or image-embedded notes that
// can balloon to multi-MB; reading them entirely into memory and then running
// regexes over them stalls the scanner with no useful link signal in return.
const maxFileBytes = 5 * 1024 * 1024 // 5 MB

// Analyze parses a markdown file and emits a note node + link edges.
func (a *Analyzer) Analyze(path string) ([]*model.Node, []*model.Edge, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("stat %s: %w", path, err)
	}

	n := newNote(path)

	if info.Size() > maxFileBytes {
		return []*model.Node{n.skippedForSize(info.Size())}, nil, nil
	}

	src, err := os.ReadFile(path) //nolint:gosec // G304: path is from filesystem walker, not user input
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}

	links := linkScan{
		noteID: n.id,
		text:   markdownSource(src).withoutCodeBlocks().withoutInlineCode(),
		seen:   make(map[string]bool), // dedupe identical link targets within one file
	}
	edges := links.wikiLinks()
	edges = append(edges, links.markdownLinks()...)

	return []*model.Node{n.node()}, edges, nil
}

// note is one markdown file: its canonical ID, display stem and path.
type note struct {
	id   string
	stem string
	path string
}

// newNote derives the canonical note ID and display stem from a markdown file path.
func newNote(path string) note {
	dir := filepath.Base(filepath.Dir(path))
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return note{id: fmt.Sprintf("note:%s/%s", dir, stem), stem: stem, path: path}
}

// node builds the graph node for the note.
func (n note) node() *model.Node {
	return &model.Node{
		ID:       n.id,
		Name:     n.stem,
		Type:     model.NodeNote,
		Language: "markdown",
		Path:     n.path,
	}
}

// skippedForSize builds a note node for a markdown file that exceeds the
// scan size cap. The file is visible in the graph but no link extraction runs.
func (n note) skippedForSize(size int64) *model.Node {
	node := n.node()
	node.Properties = map[string]string{
		"skipped":      "size",
		"size_bytes":   fmt.Sprintf("%d", size),
		"max_capacity": fmt.Sprintf("%d", maxFileBytes),
	}
	return node
}

// linkScan extracts link edges from one note's text. seen is shared across
// link types so a wiki-link and an md-link to the same target dedupe to one edge.
type linkScan struct {
	noteID string
	text   markdownSource
	seen   map[string]bool
}

// wikiLinks emits an EdgeDependency for each unique [[target]] / [[target|display]].
func (ls linkScan) wikiLinks() []*model.Edge {
	var edges []*model.Edge
	for _, m := range wikiLinkRe.FindAllStringSubmatch(string(ls.text), -1) {
		inner := wikiLinkBody(strings.TrimSpace(m[1]))
		if inner == "" {
			continue
		}
		linkTarget, display := inner.split()
		if linkTarget == "" {
			continue
		}
		if !ls.firstSight("wiki|" + linkTarget) {
			continue
		}
		edges = append(edges, &model.Edge{
			Source:     ls.noteID,
			Target:     "wikilink:" + linkTarget,
			Type:       model.EdgeDependency,
			Label:      display,
			Confidence: 0.9,
		})
	}
	return edges
}

// markdownLinks emits an EdgeDependency for each unique relative .md link.
// External URLs, mailto:, anchors, and non-markdown targets are skipped.
func (ls linkScan) markdownLinks() []*model.Edge {
	var edges []*model.Edge
	for _, m := range mdLinkRe.FindAllStringSubmatch(string(ls.text), -1) {
		display := strings.TrimSpace(m[1])
		linkTarget, ok := mdLinkRef(strings.TrimSpace(m[2])).relativeTarget()
		if !ok {
			continue
		}
		if !ls.firstSight("md|" + linkTarget) {
			continue
		}
		edges = append(edges, &model.Edge{
			Source:     ls.noteID,
			Target:     "wikilink:" + linkTarget,
			Type:       model.EdgeDependency,
			Label:      display,
			Confidence: 0.85,
		})
	}
	return edges
}

// firstSight records key as seen and reports whether the caller should proceed
// (true on first sight, false if already seen).
func (ls linkScan) firstSight(key string) bool {
	if ls.seen[key] {
		return false
	}
	ls.seen[key] = true
	return true
}

// wikiLinkBody is the text between [[ and ]] of an Obsidian wiki-link.
// Forms: "name", "name|display", "name#section", "name#section|display", "folder/name".
type wikiLinkBody string

// split returns the link target (stripped of #section, |display) and the
// display text, which defaults to the target.
func (body wikiLinkBody) split() (target, display string) {
	inner := string(body)
	if i := strings.Index(inner, "|"); i >= 0 {
		display = strings.TrimSpace(inner[i+1:])
		inner = inner[:i]
	}
	if i := strings.Index(inner, "#"); i >= 0 {
		inner = inner[:i]
	}
	target = strings.TrimSpace(inner)
	if display == "" {
		display = target
	}
	return target, display
}

// mdLinkRef is the target of a standard markdown link, as written.
type mdLinkRef string

// relativeTarget extracts the basename (without extension) of a relative markdown link.
// Skips external URLs (scheme://...), mailto, same-page anchors, and non-.md targets.
func (ref mdLinkRef) relativeTarget() (string, bool) {
	if ref == "" || strings.HasPrefix(string(ref), "#") {
		return "", false
	}
	if ref.isExternal() {
		return "", false
	}
	ref = ref.withoutFragment()
	if !ref.isMarkdownFile() {
		return "", false
	}
	raw := string(ref)
	stem := strings.TrimSpace(strings.TrimSuffix(filepath.Base(raw), filepath.Ext(raw)))
	if stem == "" {
		return "", false
	}
	return stem, true
}

// isExternal reports whether ref points outside the local markdown tree:
// either a scheme-qualified URL or one of the special protocols (mailto:/tel:).
func (ref mdLinkRef) isExternal() bool {
	if strings.Contains(string(ref), "://") {
		return true
	}
	for _, prefix := range nonRelativeMarkdownPrefixes {
		if strings.HasPrefix(string(ref), prefix) {
			return true
		}
	}
	return false
}

// withoutFragment returns ref with any "#fragment" or "?query" suffix removed.
func (ref mdLinkRef) withoutFragment() mdLinkRef {
	if i := strings.IndexAny(string(ref), "#?"); i >= 0 {
		return ref[:i]
	}
	return ref
}

// isMarkdownFile reports whether ref ends in .md or .markdown (case-insensitive).
func (ref mdLinkRef) isMarkdownFile() bool {
	ext := strings.ToLower(filepath.Ext(string(ref)))
	return ext == ".md" || ext == ".markdown"
}

// markdownSource is the text of a markdown file.
type markdownSource string

// withoutCodeBlocks blanks fenced code blocks (``` or ~~~) so links inside them are ignored.
// Matching is fence-symbol aware: a ``` block can only be closed by ``` (and ~~~ by ~~~),
// preventing a stray fence inside a code block from prematurely re-opening parsing.
func (src markdownSource) withoutCodeBlocks() markdownSource {
	lines := strings.Split(string(src), "\n")
	out := make([]string, 0, len(lines))
	inBlock := false
	var fenceChar byte
	for _, raw := range lines {
		line := sourceLine(raw)
		if !inBlock {
			if opened, ch := line.openingFence(); opened {
				fenceChar = ch
				inBlock = true
				out = append(out, "")
				continue
			}
			out = append(out, raw)
			continue
		}
		if line.closesFence(fenceChar) {
			inBlock = false
		}
		out = append(out, "")
	}
	return markdownSource(strings.Join(out, "\n"))
}

// sourceLine is one line of a markdown file.
type sourceLine string

// openingFence reports whether the line starts a fenced code block and, if so,
// returns the fence character ('`' or '~').
func (line sourceLine) openingFence() (bool, byte) {
	if fenceOpenRe.FindStringIndex(string(line)) == nil {
		return false, 0
	}
	trimmed := strings.TrimLeft(string(line), " \t")
	if trimmed == "" {
		return true, 0
	}
	return true, trimmed[0]
}

// closesFence reports whether the line closes a code block opened with fenceChar.
// Only the matching fence character can close the block — a stray fence of
// the other kind inside a block does not terminate it.
func (line sourceLine) closesFence(fenceChar byte) bool {
	trimmed := strings.TrimLeft(string(line), " \t")
	switch fenceChar {
	case '`':
		return strings.HasPrefix(trimmed, "```")
	case '~':
		return strings.HasPrefix(trimmed, "~~~")
	}
	return false
}

// withoutInlineCode replaces backtick-delimited inline code spans with spaces of equal length,
// so links inside `code` are ignored without shifting line/col positions.
func (src markdownSource) withoutInlineCode() markdownSource {
	var b strings.Builder
	b.Grow(len(src))
	i := 0
	for i < len(src) {
		if src[i] != '`' {
			b.WriteByte(src[i])
			i++
			continue
		}
		runLen, afterOpen := src.backtickRunAt(i)
		end := src.closingRun(afterOpen, runLen)
		if end == -1 {
			b.WriteString(string(src[i:afterOpen]))
			i = afterOpen
			continue
		}
		src.writeSpaceMask(&b, i, end+runLen)
		i = end + runLen
	}
	return markdownSource(b.String())
}

// backtickRunAt counts a contiguous run of backticks starting at i, returning
// its length and the index just past the run.
func (src markdownSource) backtickRunAt(i int) (int, int) {
	j := i
	for j < len(src) && src[j] == '`' {
		j++
	}
	return j - i, j
}

// closingRun searches src[from:] for a backtick run of exactly length runLen
// and returns its starting index, or -1 if no matching closing run exists.
func (src markdownSource) closingRun(from, runLen int) int {
	for k := from; k < len(src); {
		if src[k] != '`' {
			k++
			continue
		}
		_, m := src.backtickRunAt(k)
		if m-k == runLen {
			return k
		}
		k = m
	}
	return -1
}

// writeSpaceMask writes src[start:end] to b with every non-newline character
// replaced by a space, preserving line/column offsets.
func (src markdownSource) writeSpaceMask(b *strings.Builder, start, end int) {
	for p := start; p < end; p++ {
		if src[p] == '\n' {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
	}
}
