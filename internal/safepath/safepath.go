// Package safepath validates user-supplied filesystem paths for scan operations.
package safepath

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// pathSet is a list of absolute paths checked together: a path and its
// symlink-resolved form on one side, the directories it must or must not sit
// under on the other.
type pathSet []string

// sensitiveRoots are directories that should never be scanned.
var sensitiveRoots = pathSet{
	"/etc",
	"/proc",
	"/sys",
	"/dev",
}

// sensitiveDotDirs are home-directory dotfiles that should never be scanned.
var sensitiveDotDirs = []string{
	".ssh",
	".gnupg",
	".aws",
	".config/gcloud",
}

// AllowedDirsEnv names the environment variable that opts the server into an
// allowlist for scan roots. Its value is a PATH-style list of absolute
// directory paths (colon-separated on Unix, os.PathListSeparator generally).
// When set, ValidateScanPath refuses any scan whose symlink-resolved target is
// not at or under one of the listed directories. When unset, scans fall back to
// the sensitive-root/dotdir denylist only.
const AllowedDirsEnv = "RIDGE_ALLOWED_DIRS"

// AllowedDirs parses AllowedDirsEnv into a list of symlink-resolved absolute
// directories. The bool reports whether an allowlist is configured at all: it
// is true whenever the env var holds any non-whitespace content, even if every
// entry failed to resolve. That makes a set-but-unusable allowlist fail closed
// (nothing matches an empty dir list, so every scan is refused) rather than
// silently reverting to permit-all. When the env var is unset or blank the bool
// is false and the caller should apply denylist-only behavior.
func AllowedDirs() ([]string, bool) {
	raw := os.Getenv(AllowedDirsEnv)
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var dirs []string
	for _, entry := range strings.Split(raw, string(os.PathListSeparator)) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		abs, err := filepath.Abs(entry)
		if err != nil {
			continue
		}
		// Resolve symlinks so containment compares what the kernel opens, not
		// the lexical path (the HG-5 idiom, applied to the allowlist side too).
		if resolved, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			dirs = append(dirs, resolved)
		} else {
			dirs = append(dirs, filepath.Clean(abs))
		}
	}
	return dirs, true
}

// ValidateScanPath checks that a path is safe for scanning.
// Returns an error if the path is empty, doesn't exist, is not a directory,
// or points to a sensitive location.
func ValidateScanPath(path string) error {
	if path == "" {
		return fmt.Errorf("path is required")
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}
	target := scanTarget{abs: absPath}

	if hit := target.deniedRoot(); hit != "" {
		return fmt.Errorf("scanning %s is not allowed", hit)
	}

	if err := target.requireDir(); err != nil {
		return err
	}

	return target.checkAllowlist(AllowedDirs())
}

// scanTarget is the absolute form of a path given to ValidateScanPath.
type scanTarget struct {
	abs string
}

// requireDir verifies that the target exists and is a directory.
func (st scanTarget) requireDir() error {
	info, err := os.Stat(st.abs)
	if err != nil {
		return fmt.Errorf("path does not exist: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("path is not a directory: %s", st.abs)
	}
	return nil
}

// checkAllowlist enforces the RIDGE_ALLOWED_DIRS allowlist when configured is
// true. The scan path's symlinks are resolved before the containment check so
// a symlink at or under an allowed dir that points outside it is refused, and
// so t.TempDir()-style paths (/var -> /private/var on macOS) match
// consistently against the already-resolved allowlist entries.
func (st scanTarget) checkAllowlist(dirs pathSet, configured bool) error {
	if !configured {
		return nil
	}
	resolvedScan := st.abs
	if r, rerr := filepath.EvalSymlinks(st.abs); rerr == nil {
		resolvedScan = r
	}
	if (pathSet{resolvedScan}).firstHolder(dirs) == "" {
		return fmt.Errorf("scanning %s is not allowed: path is outside the %s allowlist", st.abs, AllowedDirsEnv)
	}
	return nil
}

// checked returns the absolute path plus its symlink-resolved form so
// sensitivity checks see what the kernel will actually open. EvalSymlinks
// failure is non-fatal here because non-existent paths fail more clearly at
// the later os.Stat check.
func (st scanTarget) checked() pathSet {
	resolved, err := filepath.EvalSymlinks(st.abs)
	if err != nil {
		return pathSet{st.abs}
	}
	return pathSet{st.abs, resolved}
}

// deniedRoot returns the first sensitive root, then the first $HOME dotdir,
// that the target sits at or under, or "" if none.
func (st scanTarget) deniedRoot() string {
	paths := st.checked()
	if hit := paths.firstHolder(sensitiveRoots); hit != "" {
		return hit
	}
	return paths.firstHolder(sensitiveDotDirPaths())
}

// sensitiveDotDirPaths returns sensitiveDotDirs joined to $HOME, or nothing
// when there is no $HOME.
func sensitiveDotDirPaths() pathSet {
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil
	}
	dirs := make(pathSet, 0, len(sensitiveDotDirs))
	for _, dotDir := range sensitiveDotDirs {
		dirs = append(dirs, filepath.Join(home, dotDir))
	}
	return dirs
}

// firstHolder returns the first entry of roots that any path in ps equals or
// sits inside, or "" if none. Paths are tried in order, and roots in order for
// each path. The trailing separator defeats sibling-prefix tricks like
// "/etc-evil".
func (ps pathSet) firstHolder(roots pathSet) string {
	for _, p := range ps {
		for _, root := range roots {
			if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
				return root
			}
		}
	}
	return ""
}

// OutputPath is a file to be written and the directory it must stay within.
type OutputPath struct {
	File    string
	BaseDir string
}

// Validate checks that File resolves to within BaseDir.
// Unlike ValidateScanPath, the file does not need to exist yet (it may be
// created). The check uses filepath.Rel containment instead of HasPrefix
// (which is bypassable by sibling-prefix tricks like
// /tmp/baseEvil vs /tmp/base) and resolves symlinks on BaseDir AND on
// the deepest existing ancestor of File, so a symlink under BaseDir
// can't redirect the write outside it.
//
// Returns an error if the path escapes BaseDir, targets a sensitive root,
// or fails resolution.
func (op OutputPath) Validate() error {
	if op.File == "" {
		return fmt.Errorf("file path is required")
	}

	resolved, err := op.resolve()
	if err != nil {
		return err
	}

	// Lexical Rel containment on the resolved values. Catches both `..`
	// escapes and sibling-prefix tricks that HasPrefix would have missed.
	if err := resolved.containment(); err != nil {
		return err
	}

	// Defense in depth: also reject writes to sensitive roots even if
	// BaseDir overlapped them.
	if hit := (pathSet{resolved.File}).firstHolder(sensitiveRoots); hit != "" {
		return fmt.Errorf("writing to %s is not allowed", hit)
	}

	return nil
}

// resolve returns op with both paths made absolute, cleaned and
// symlink-resolved.
func (op OutputPath) resolve() (OutputPath, error) {
	absBase, err := filepath.Abs(op.BaseDir)
	if err != nil {
		return OutputPath{}, fmt.Errorf("resolving base directory: %w", err)
	}
	absBase = filepath.Clean(absBase)

	absFile, err := filepath.Abs(op.File)
	if err != nil {
		return OutputPath{}, fmt.Errorf("resolving file path: %w", err)
	}
	absFile = filepath.Clean(absFile)

	// Resolve symlinks on BaseDir. BaseDir is expected to exist; if it
	// doesn't, EvalSymlinks fails and we surface the error rather than
	// silently allowing.
	resolvedBase, err := filepath.EvalSymlinks(absBase)
	if err != nil {
		return OutputPath{}, fmt.Errorf("resolving base directory symlinks: %w", err)
	}

	// Resolve symlinks on the deepest existing ancestor of File. The
	// file itself may not exist yet (this is a write check), but any
	// existing ancestor directory could be a symlink that redirects the
	// write outside BaseDir.
	resolvedFile, err := OutputPath{File: absFile}.evalDeepestAncestor()
	if err != nil {
		return OutputPath{}, fmt.Errorf("resolving file path symlinks: %w", err)
	}
	return OutputPath{File: resolvedFile, BaseDir: resolvedBase}, nil
}

// evalDeepestAncestor returns File with the deepest existing ancestor
// directory's symlinks resolved. The basename (and any non-existent
// intermediate components) is appended unchanged. This lets Validate
// accept paths to files that do not yet exist while still defeating
// symlinked-ancestor tricks.
func (op OutputPath) evalDeepestAncestor() (string, error) {
	cur := op.File
	suffix := ""
	for {
		if _, err := os.Lstat(cur); err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			if suffix == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, suffix), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			// Reached the filesystem root and nothing existed; treat the
			// original path as already-canonical.
			return op.File, nil
		}
		base := filepath.Base(cur)
		if suffix == "" {
			suffix = base
		} else {
			suffix = filepath.Join(base, suffix)
		}
		cur = parent
	}
}

// containment reports an error unless File sits strictly inside BaseDir.
func (op OutputPath) containment() error {
	rel, err := filepath.Rel(op.BaseDir, op.File)
	if err != nil {
		return fmt.Errorf("file path %s is outside allowed directory %s", op.File, op.BaseDir)
	}
	if rel == "." {
		// `file == base` is not a valid output path.
		return fmt.Errorf("file path equals base directory %s", op.BaseDir)
	}
	if strings.HasPrefix(rel, "..") {
		return fmt.Errorf("file path %s is outside allowed directory %s", op.File, op.BaseDir)
	}
	return nil
}
