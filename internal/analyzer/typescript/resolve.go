package typescript

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
)

// svelteExt is the extension of Svelte component files.
const svelteExt = ".svelte"

// moduleStem drops the TypeScript extension from path. Svelte components keep
// theirs so +page.svelte and +page.ts in one folder get different IDs, and so
// does a "state.svelte.ts" module, which would otherwise take the ID of a
// "state.svelte" component next to it.
func moduleStem(path string) string {
	ext := filepath.Ext(path)
	if ext == svelteExt {
		return path
	}
	stem := strings.TrimSuffix(path, ext)
	if filepath.Ext(stem) == svelteExt {
		return path
	}
	return stem
}

// scanFile is a source file together with the scan root it was found under;
// "" for root when there is none. The two decide the module's node ID.
type scanFile struct {
	root string // absolute scan root; "" when unknown
	path string // absolute path of the file
}

// name is the file name as modules are labelled: without its extension for
// TypeScript ("app" for app.ts), in full for Svelte ("App.svelte").
func (f scanFile) name() string {
	return moduleStem(filepath.Base(f.path))
}

// rel returns the path relative to the root with forward slashes. ok is false
// when there is no root or the file is not inside it.
func (f scanFile) rel() (string, bool) {
	return common.RelToRoot(f.root, f.path)
}

// id builds the node ID for the module.
//
// With a scan root the ID is the root-relative path without its extension
// ("mod:src/lib/server/ai/ports/outbound/index"), so every file gets its own
// node. Without one, or for a file outside the root, it falls back to the
// parent-folder form ("mod:outbound/index"), which collides for same-named
// files in same-named folders.
func (f scanFile) id() string {
	if rel, ok := f.rel(); ok {
		return "mod:" + moduleStem(rel)
	}
	return fmt.Sprintf("mod:%s/%s", filepath.Base(filepath.Dir(f.path)), f.name())
}

// importer identifies the file whose imports are being resolved.
type importer struct {
	scanFile
	modID   string
	aliases aliasSet // import aliases in force for the file
}

// importerFor describes file for import resolution. Alias config is only
// looked up when a scan root bounds the search for it.
func (a *Analyzer) importerFor(file scanFile) importer {
	im := importer{scanFile: file, modID: file.id()}
	if file.root != "" {
		im.aliases = a.aliases.forFile(im.configSearch())
	}
	return im
}

// configSearch looks for the importing file's alias config from its directory
// up to the scan root.
func (im importer) configSearch() configSearch {
	return configSearch{root: im.root, start: filepath.Dir(im.path)}
}

// target returns the edge target for an import specifier: the module ID of
// the file it points at when that file is a module inside the scan
// root, otherwise the unresolved "import:<specifier>" placeholder.
func (im importer) target(spec importSpec) string {
	if path, ok := im.sourceFile(spec); ok {
		if file := (scanFile{root: im.root, path: path}); file.inside() {
			return file.id()
		}
	}
	return spec.placeholder()
}

// inside reports whether the file sits under the scan root.
func (f scanFile) inside() bool {
	_, ok := f.rel()
	return ok
}

// sourceFile finds the TypeScript file spec refers to: next to the importing
// file for a relative specifier, through the project's aliases otherwise.
func (im importer) sourceFile(spec importSpec) (string, bool) {
	switch {
	case im.root == "":
		return "", false
	case spec.isRelative():
		return moduleBase(filepath.Join(filepath.Dir(im.path), string(spec))).resolve()
	default:
		return im.aliases.resolve(spec)
	}
}

// importSpec is an import specifier as written in source: "./a", "$lib/x",
// "react".
type importSpec string

// isRelative reports whether the specifier is relative to the importing file.
func (s importSpec) isRelative() bool {
	return s == "." || s == ".." || strings.HasPrefix(string(s), "./") || strings.HasPrefix(string(s), "../")
}

// placeholder is the edge target for a specifier that does not resolve to a
// module in the scan.
func (s importSpec) placeholder() string {
	return "import:" + string(s)
}

// jsToTS maps the JavaScript extensions TypeScript sources write in import
// specifiers ("./crs.js") to the source extensions they compile from.
var jsToTS = map[string][]string{
	".js":  {".ts", ".tsx"},
	".jsx": {".tsx"},
	".mjs": {".mts"},
	".cjs": {".cts"},
}

// moduleBase is an absolute import target before resolution: the path an
// import names, which may lack an extension, use a .js one, or be a directory.
type moduleBase string

// resolve finds the TypeScript source file the base refers to, following the
// order TypeScript's bundler resolution uses: the path itself, source
// extensions, then a directory index. Files this analyzer does not parse
// (.json, .css) are not matched, so those imports stay unresolved.
func (b moduleBase) resolve() (string, bool) {
	for _, c := range b.candidates() {
		// The candidate comes from an import specifier in scanned source and is
		// only stat'ed; the caller rejects results outside the scan root.
		info, err := os.Stat(c) // #nosec G703 -- see comment above
		if err == nil && info.Mode().IsRegular() {
			return c, true
		}
	}
	return "", false
}

// sourceExts are the extensions an import specifier may name outright.
var sourceExts = map[string]bool{".ts": true, ".tsx": true, svelteExt: true}

// candidates lists the files the base may refer to, in the order they are
// tried.
func (b moduleBase) candidates() []string {
	base := string(b)
	var candidates []string
	ext := filepath.Ext(base)
	if sourceExts[ext] {
		candidates = append(candidates, base)
	}
	stem := strings.TrimSuffix(base, ext)
	for _, tsExt := range jsToTS[ext] {
		candidates = append(candidates, stem+tsExt)
	}
	return append(candidates,
		base+".ts", base+".tsx",
		filepath.Join(base, "index.ts"), filepath.Join(base, "index.tsx"),
	)
}
