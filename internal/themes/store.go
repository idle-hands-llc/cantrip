package themes

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

const slugPattern = `[a-z0-9][a-z0-9-]{0,31}`

var (
	slugRE        = regexp.MustCompile(`^` + slugPattern + `$`)
	publishTempRE = regexp.MustCompile(`^\.cantrip-[A-Z2-7]{26,}$`)
)

func ValidSlug(slug string) bool { return slugRE.MatchString(slug) }

// CustomSlug accepts only a namespaced custom ID, not a built-in or a path.
func CustomSlug(id string) (string, bool) {
	slug, ok := strings.CutPrefix(id, "custom/")
	return slug, ok && ValidSlug(slug)
}

// Store keeps editable files separate from disposable compiler outputs.
// Its operations access the filesystem; resolve and use it off the audio path.
type Store struct {
	Sources string
	Cache   string

	sourceDirFS fs.FS // Directory entries can differ from pathname lookups on case-insensitive filesystems.
}

type CustomTheme struct {
	ID          string   `json:"id"`
	SourcePath  string   `json:"source_path"`
	Revision    [32]byte `json:"-"`
	SourceError error    `json:"-"`
}

func (s Store) Discover() ([]CustomTheme, error) { return s.discover(false) }

// DiscoverRevisions adds content identity using the same directory read as discovery.
func (s Store) DiscoverRevisions() ([]CustomTheme, error) { return s.discover(true) }

func (s Store) discover(revisions bool) ([]CustomTheme, error) {
	rows := []CustomTheme{}
	root, err := openStoreRoot(s.Sources, s.Cache, false)
	if errors.Is(err, os.ErrNotExist) {
		return rows, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := s.sourceEntries(root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		slug, ok := strings.CutSuffix(entry.Name(), ".frag")
		if ok && ValidSlug(slug) && entry.Type().IsRegular() {
			row := CustomTheme{ID: "custom/" + slug, SourcePath: filepath.Join(s.Sources, entry.Name())}
			if revisions {
				source, err := readSourceLeaf(root, entry.Name())
				row.Revision, row.SourceError = sha256.Sum256(source), err
			}
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b CustomTheme) int { return strings.Compare(a.ID, b.ID) })
	return rows, nil
}

func (s Store) sourceEntries(root *os.Root) ([]fs.DirEntry, error) {
	if s.sourceDirFS != nil {
		return fs.ReadDir(s.sourceDirFS, ".")
	}
	return fs.ReadDir(root.FS(), ".")
}

func (s Store) SourceDir() string { return s.Sources }

// CacheIdentity lets a renderer compare roots without interpreting a path from a frame.
// Hash the exact themes_cache_dir from `cantrip paths --json` as lowercase SHA-256 hex.
func (s Store) CacheIdentity() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s.Cache))) }

// ReadSourceFile checks only an explicit local input; it cannot be selected as a theme.
func ReadSourceFile(path string) ([]byte, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	abs = canonicalRoot(abs)
	root, err := openDirectory(filepath.Dir(abs), false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readSourceLeaf(root, filepath.Base(abs))
}

// SourceRevision fingerprints the bounded editable source, not its timestamp.
func (s Store) SourceRevision(slug string) ([32]byte, error) {
	source, err := s.ReadSource(slug)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(source), nil
}

func (s Store) ReadSource(slug string) ([]byte, error) {
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("invalid theme slug %q", slug)
	}
	root, err := openStoreRoot(s.Sources, s.Cache, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	leaf := slug + ".frag"
	// On a case-insensitive volume, opening a lowercase spelling alone could
	// select an uppercase file that discovery rejects.
	entries, err := s.sourceEntries(root)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == leaf }) {
		return nil, &os.PathError{Op: "open", Path: leaf, Err: os.ErrNotExist}
	}
	return readSourceLeaf(root, leaf)
}

func readSourceLeaf(root *os.Root, leaf string) ([]byte, error) {
	file, _, err := openRegular(root, leaf)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSourceBytes+1))
	if len(data) > maxSourceBytes {
		return nil, fmt.Errorf("%s: theme source exceeds %d bytes", leaf, maxSourceBytes)
	}
	return data, err
}

// WriteSource publishes a new source and never replaces any existing entry.
func (s Store) WriteSource(slug string, source []byte) (string, error) {
	if !ValidSlug(slug) {
		return "", fmt.Errorf("invalid theme slug %q", slug)
	}
	if len(source) > maxSourceBytes {
		return "", fmt.Errorf("theme source exceeds %d bytes", maxSourceBytes)
	}
	root, err := openStoreRoot(s.Sources, s.Cache, true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	leaf := slug + ".frag"
	if err := publishNew(root, leaf, source); err != nil {
		return "", err
	}
	return filepath.Join(s.Sources, leaf), nil
}

//go:embed spec.md
var v1Spec string

func Spec() string { return v1Spec }

// EnsureGuide is for explicit author commands only. Once created, the copy
// belongs to the user; the embedded spec is authoritative.
func (s Store) EnsureGuide() error {
	root, err := openStoreRoot(s.Sources, s.Cache, true)
	if err != nil {
		return err
	}
	defer root.Close()
	const leaf = "README.md"
	if err := publishNew(root, leaf, []byte(Spec())); !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := root.Lstat(leaf)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", leaf)
	}
	return nil
}

func publishNew(root *os.Root, leaf string, data []byte) error {
	return publishThemeFile(root, ".cantrip-", leaf, data, root.Link)
}

func publishThemeFile(root *os.Root, stagePrefix, leaf string, data []byte, publish func(staged, leaf string) error) error {
	name := stagePrefix + rand.Text()
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return publish(name, leaf)
}

func openRegular(root *os.Root, leaf string) (*os.File, os.FileInfo, error) {
	before, err := root.Lstat(leaf)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", leaf)
	}
	file, err := root.OpenFile(leaf, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && !os.SameFile(info, before) {
		err = fmt.Errorf("%s changed while opening it", leaf)
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

func openStoreRoot(path, peer string, create bool) (*os.Root, error) {
	if !filepath.IsAbs(path) || !filepath.IsAbs(peer) {
		return nil, fmt.Errorf("theme source and cache roots must be absolute paths")
	}
	path, peer = canonicalRoot(path), canonicalRoot(peer)
	if rootsOverlap(path, peer) {
		return nil, fmt.Errorf("theme source and cache roots must be disjoint")
	}
	root, err := openThemeRoot(path, create)
	if err != nil {
		return nil, fmt.Errorf("theme root %s: %w", path, err)
	}
	if rootsOverlap(path, peer) { // Includes aliases on case-insensitive filesystems.
		root.Close()
		return nil, fmt.Errorf("theme source and cache roots must be disjoint")
	}
	return root, nil
}

func canonicalRoot(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "darwin" {
		// Standard system aliases (including the default TMPDIR under /var).
		for _, alias := range []string{"/var", "/tmp"} {
			if path == alias || strings.HasPrefix(path, alias+"/") {
				return "/private" + path
			}
		}
	}
	return path
}

func rootsOverlap(a, b string) bool {
	contains := func(parent, child string) bool {
		if parent == child || strings.HasPrefix(child, strings.TrimRight(parent, "/")+"/") {
			return true
		}
		parentInfo, err := os.Stat(parent)
		if err != nil {
			return false
		}
		for {
			if info, err := os.Stat(child); err == nil && os.SameFile(parentInfo, info) {
				return true
			}
			next := filepath.Dir(child)
			if next == child {
				return false
			}
			child = next
		}
	}
	return contains(a, b) || contains(b, a)
}

func openThemeRoot(path string, create bool) (*os.Root, error) {
	root, err := openDirectory(path, create)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil || !privateMode(info, 0700) {
		root.Close()
		return nil, fmt.Errorf("directory must be owned by you with mode 0700")
	}
	return root, nil
}

func openDirectory(path string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot("/")
	if err != nil {
		return nil, err
	}
	for name := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		if name == "" {
			continue
		}
		child, err := openDirectoryLeaf(root, name)
		if create && errors.Is(err, os.ErrNotExist) {
			if err = root.Mkdir(name, 0700); err == nil || errors.Is(err, os.ErrExist) {
				child, err = openDirectoryLeaf(root, name)
			}
		}
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}

func openDirectoryLeaf(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory (symlinks are not allowed)", name)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, openErr := child.Stat(".")
	current, statErr := parent.Lstat(name)
	if openErr != nil || statErr != nil || !os.SameFile(info, opened) || !os.SameFile(info, current) {
		child.Close()
		return nil, fmt.Errorf("%s changed while opening it", name)
	}
	return child, nil
}

func privateMode(info os.FileInfo, mode os.FileMode) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && info.Mode().Perm() == mode
}
