package typescript

import (
	"encoding/json"
	"iter"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/olgasafonova/ridge/internal/analyzer/common"
	"github.com/olgasafonova/ridge/internal/jsonc"
)

// Import aliases let a specifier such as "$lib/server/ai" or "#lib/trace.ts"
// stand for a path inside the project. Three sources declare them, read here
// in this order:
//
//   - tsconfig.json compilerOptions.paths, following relative "extends"
//   - package.json "imports" (Node subpath imports, keys starting with "#")
//   - SvelteKit's built-in "$lib" -> src/lib, when the project depends on
//     @sveltejs/kit. SvelteKit writes that alias into the generated
//     .svelte-kit/tsconfig.json, which a fresh checkout does not have. A $lib
//     declared in tsconfig is tried first.

// aliasRule maps one alias pattern to its candidate targets. Pattern and
// targets may each contain a single "*"; targets are absolute paths.
type aliasRule struct {
	pattern string
	targets []string
}

// aliasSet is a project's alias rules, most specific pattern first.
type aliasSet []aliasRule

// resolve returns the TypeScript source file spec points at through an alias.
func (s aliasSet) resolve(spec importSpec) (string, bool) {
	for _, rule := range s {
		if file, ok := rule.resolve(spec); ok {
			return file, true
		}
	}
	return "", false
}

// resolve tries each of the rule's targets for spec and returns the first
// that is a source file.
func (r aliasRule) resolve(spec importSpec) (string, bool) {
	star, ok := r.match(spec)
	if !ok {
		return "", false
	}
	for _, target := range r.targets {
		if file, found := moduleBase(strings.Replace(target, "*", star, 1)).resolve(); found {
			return file, true
		}
	}
	return "", false
}

// match reports whether spec matches the rule's pattern and returns the text
// the "*" stands for (empty for an exact pattern). Prefix and suffix must not
// overlap, so the suffix is cut from what is left after the prefix.
func (r aliasRule) match(spec importSpec) (string, bool) {
	prefix, suffix, wildcard := strings.Cut(r.pattern, "*")
	if !wildcard {
		return "", r.pattern == string(spec)
	}
	rest, ok := strings.CutPrefix(string(spec), prefix)
	if !ok {
		return "", false
	}
	if star, ok := strings.CutSuffix(rest, suffix); ok {
		return star, true
	}
	return "", false
}

// prefixLen is the length of the pattern's literal text before the "*".
func (r aliasRule) prefixLen() int {
	prefix, _, _ := strings.Cut(r.pattern, "*")
	return len(prefix)
}

// sorted orders rules so the longest literal prefix wins, as TypeScript does.
func (s aliasSet) sorted() aliasSet {
	sort.SliceStable(s, func(i, j int) bool {
		return s[i].prefixLen() > s[j].prefixLen()
	})
	return s
}

// aliasCache remembers parsed alias config per config file. An analyzer lives
// as long as the server does, so entries are revalidated against the file's
// modification time and size on every lookup.
type aliasCache struct {
	mu      sync.Mutex
	entries map[configFile]aliasEntry
}

type aliasEntry struct {
	modTime time.Time
	size    int64
	rules   aliasSet
}

// fresh reports whether the entry was cached from the file info describes.
func (e aliasEntry) fresh(info os.FileInfo) bool {
	return e.modTime.Equal(info.ModTime()) && e.size == info.Size()
}

func newAliasCache() *aliasCache {
	return &aliasCache{entries: make(map[configFile]aliasEntry)}
}

// forFile returns the alias rules that apply to a source file: those of the
// nearest tsconfig.json and the nearest package.json the search finds.
func (c *aliasCache) forFile(search configSearch) aliasSet {
	var rules aliasSet
	if cfg, ok := search.nearest("tsconfig.json"); ok {
		rules = append(rules, c.load(cfg, configFile.tsconfigAliases)...)
	}
	if pkg, ok := search.nearest("package.json"); ok {
		rules = append(rules, c.load(pkg, configFile.packageAliases)...)
	}
	return rules.sorted()
}

// load returns the cached rules for a config file, re-parsing when the file
// changed since it was cached.
func (c *aliasCache) load(file configFile, parse func(configFile) aliasSet) aliasSet {
	info, err := os.Stat(string(file))
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[file]; ok && e.fresh(info) {
		return e.rules
	}
	rules := parse(file)
	c.entries[file] = aliasEntry{modTime: info.ModTime(), size: info.Size(), rules: rules}
	return rules
}

// configSearch looks for config files from a source file's directory up to
// the scan root, never above it.
type configSearch struct {
	root  string // scan root: the search stops here
	start string // directory the search begins in
}

// nearest walks from start up to root looking for a regular file called name.
func (cs configSearch) nearest(name string) (configFile, bool) {
	for dir := range cs.dirs() {
		if candidate := configFile(filepath.Join(dir, name)); candidate.isRegular() {
			return candidate, true
		}
	}
	return "", false
}

// dirs yields start and each parent directory up to the scan root, stopping
// at the root or at the top of the filesystem.
func (cs configSearch) dirs() iter.Seq[string] {
	return func(yield func(string) bool) {
		for dir := cs.start; ; dir = filepath.Dir(dir) {
			if _, inside := common.RelToRoot(cs.root, dir); !inside || !yield(dir) {
				return
			}
			if filepath.Dir(dir) == dir {
				return
			}
		}
	}
}

// configFile is the path of a tsconfig.json or package.json found by walking
// up from a scanned source file, as in internal/detector's environment checks.
// Its methods read and parse it.
type configFile string

// dir is the directory the config file sits in, which its paths resolve
// against.
func (f configFile) dir() string {
	return filepath.Dir(string(f))
}

// isRegular reports whether the file exists and is a regular file.
func (f configFile) isRegular() bool {
	info, err := os.Stat(string(f))
	return err == nil && info.Mode().IsRegular()
}

// readJSONC decodes the file into v, allowing comments and trailing commas.
func (f configFile) readJSONC(v any) bool {
	data, err := os.ReadFile(string(f)) //nolint:gosec // G304: config file found by walking up from a scanned source file, inside the scan root
	if err != nil {
		return false
	}
	return json.Unmarshal(jsonc.Strip(data), v) == nil
}

// maxExtendsDepth bounds an "extends" chain so a cycle cannot loop forever.
const maxExtendsDepth = 8

// tsconfigAliases reads compilerOptions.paths from a tsconfig.json.
func (f configFile) tsconfigAliases() aliasSet {
	return f.tsconfigPaths(maxExtendsDepth)
}

// tsconfigPaths returns the paths a tsconfig declares, or failing that the
// paths of the first config it extends that declares any. TypeScript replaces
// an inherited "paths" wholesale rather than merging it, and resolves each
// target against the baseUrl, or the directory, of the config declaring it.
func (f configFile) tsconfigPaths(depth int) aliasSet {
	var cfg tsconfigJSON
	if !f.readJSONC(&cfg) {
		return nil
	}
	cfg.dir = f.dir()
	cfg.depth = depth
	if rules := cfg.declared(); len(rules) > 0 {
		return rules
	}
	return cfg.inherited()
}

// tsconfigJSON is the part of a tsconfig.json that declares aliases, plus the
// directory it was read from and how many more "extends" hops may follow it.
type tsconfigJSON struct {
	Extends         extendsValue `json:"extends"`
	CompilerOptions struct {
		BaseURL string              `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
	dir   string
	depth int
}

// declared returns the config's own paths, resolved against its baseUrl.
func (c tsconfigJSON) declared() aliasSet {
	rules := make(aliasSet, 0, len(c.CompilerOptions.Paths))
	for pattern, targets := range c.CompilerOptions.Paths {
		rules = append(rules, aliasRule{pattern: pattern, targets: c.resolveTargets(targets)})
	}
	return rules
}

// resolveTargets makes paths targets absolute, against baseUrl when the
// config sets one and its own directory otherwise.
func (c tsconfigJSON) resolveTargets(targets []string) []string {
	base := filepath.Join(c.dir, c.CompilerOptions.BaseURL)
	out := make([]string, len(targets))
	for i, target := range targets {
		out[i] = filepath.Join(base, target)
	}
	return out
}

// inherited returns the paths of the first extended config that declares
// any. Configs published in a package are not followed.
func (c tsconfigJSON) inherited() aliasSet {
	if c.depth == 0 {
		return nil
	}
	for _, parent := range c.parents() {
		if rules := parent.tsconfigPaths(c.depth - 1); len(rules) > 0 {
			return rules
		}
	}
	return nil
}

// parents returns the config files this one extends, in precedence order.
// Entries that name a published package are left out; they are not followed.
func (c tsconfigJSON) parents() []configFile {
	var files []configFile
	for _, entry := range c.Extends.list() {
		if !importSpec(entry).isRelative() {
			continue
		}
		file := filepath.Join(c.dir, entry)
		if filepath.Ext(file) != ".json" {
			file += ".json" // TypeScript lets a config leave the extension off
		}
		files = append(files, configFile(file))
	}
	return files
}

// extendsValue is a tsconfig "extends", which is a string or an array of
// strings; list decodes it.
type extendsValue json.RawMessage

// UnmarshalJSON keeps the raw bytes for list to decode.
func (e *extendsValue) UnmarshalJSON(data []byte) error {
	*e = append((*e)[:0], data...)
	return nil
}

// list returns the extended configs. With an array, later entries take
// precedence, so they are returned first.
func (e extendsValue) list() []string {
	var one string
	if json.Unmarshal(e, &one) == nil && one != "" {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(e, &many) != nil {
		return nil
	}
	for i, j := 0, len(many)-1; i < j; i, j = i+1, j-1 {
		many[i], many[j] = many[j], many[i]
	}
	return many
}

// packageAliases reads Node subpath imports from a package.json and adds
// SvelteKit's default $lib alias when the package depends on SvelteKit.
func (f configFile) packageAliases() aliasSet {
	var pkg packageJSON
	if !f.readJSONC(&pkg) {
		return nil
	}
	pkg.dir = f.dir()
	rules := pkg.subpathImports()
	if pkg.usesSvelteKit() {
		rules = append(rules, pkg.svelteKitLib()...)
	}
	return rules
}

// packageJSON is the part of a package.json that declares aliases, plus the
// directory it was read from.
type packageJSON struct {
	Imports         map[string]importValue `json:"imports"`
	Dependencies    map[string]string      `json:"dependencies"`
	DevDependencies map[string]string      `json:"devDependencies"`
	dir             string
}

// subpathImports returns the "#"-prefixed imports that point inside the
// package, resolved against its directory.
func (p packageJSON) subpathImports() aliasSet {
	var rules aliasSet
	for pattern, value := range p.Imports {
		if !strings.HasPrefix(pattern, "#") {
			continue
		}
		if target, ok := value.target(); ok {
			rules = append(rules, aliasRule{pattern: pattern, targets: []string{filepath.Join(p.dir, target)}})
		}
	}
	return rules
}

// usesSvelteKit reports whether the package depends on SvelteKit, as a
// dependency or a dev dependency.
func (p packageJSON) usesSvelteKit() bool {
	const kit = "@sveltejs/kit"
	_, dep := p.Dependencies[kit]
	_, devDep := p.DevDependencies[kit]
	return dep || devDep
}

// svelteKitLib is SvelteKit's built-in $lib alias for the package.
func (p packageJSON) svelteKitLib() aliasSet {
	lib := filepath.Join(p.dir, "src", "lib")
	return aliasSet{
		{pattern: "$lib", targets: []string{lib}},
		{pattern: "$lib/*", targets: []string{filepath.Join(lib, "*")}},
	}
}

// importValue is one package.json "imports" value: a plain string, or a
// conditions object.
type importValue json.RawMessage

// UnmarshalJSON keeps the raw bytes for target to decode.
func (v *importValue) UnmarshalJSON(data []byte) error {
	*v = append((*v)[:0], data...)
	return nil
}

// target extracts the path: the plain string, or the conditions object's
// "default" (else "import") string. Only targets inside the package ("./...")
// are aliases to source files.
func (v importValue) target() (string, bool) {
	var target string
	if json.Unmarshal(v, &target) != nil {
		var conditions map[string]json.RawMessage
		if json.Unmarshal(v, &conditions) != nil {
			return "", false
		}
		for _, key := range []string{"default", "import"} {
			if json.Unmarshal(conditions[key], &target) == nil && target != "" {
				break
			}
		}
	}
	return target, strings.HasPrefix(target, "./")
}
