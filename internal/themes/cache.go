package themes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const maxCachedArtifacts = 64 // At most 256 MiB of published, derived artifacts.

var (
	artifactLeafRE   = regexp.MustCompile(`^` + slugPattern + `\.[a-f0-9]{64}\.(qsb|msl)$`)
	ErrSourceChanged = errors.New("theme source changed during preparation")
)

// ValidArtifactLeaf covers the whole renderer-facing filename, not a path or URL.
func ValidArtifactLeaf(target Target, leaf string) bool {
	return (target == QSB || target == MSL) && strings.HasSuffix(leaf, "."+string(target)) && artifactLeafRE.MatchString(leaf)
}

// Artifact pins a regular cache leaf against eviction across processes. Keep the
// pin while a renderer may still open the leaf, including last-good fallback;
// Close relinquishes it. A prepared artifact has not been validated by a GPU.
type Artifact struct {
	Leaf     string
	file     *os.File
	refs     atomic.Int32
	revision [32]byte
}

// SourceRevision is the editable source fingerprint used when preparing the artifact.
func (a *Artifact) SourceRevision() [32]byte { return a.revision }

// Retain gives another owner a reference to an already held pin.
func (a *Artifact) Retain() { a.refs.Add(1) }

func (a *Artifact) Close() error {
	if a.refs.Add(-1) == 0 {
		return a.file.Close()
	}
	return nil
}

// OpenArtifact validates and pins an existing leaf without compiling or
// creating a cache directory. Only a leaf may be passed to the renderer.
func (s Store) OpenArtifact(ctx context.Context, target Target, leaf string) (*Artifact, error) {
	if !ValidArtifactLeaf(target, leaf) {
		return nil, fmt.Errorf("invalid %s theme artifact leaf %q", target, leaf)
	}
	root, err := openStoreRoot(s.Cache, s.Sources, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return pinArtifact(ctx, root, leaf)
}

// Prepare resolves the current revision, reuses or compiles it, then pins the
// immutable result. This may do disk I/O and run subprocesses; call it off the
// input path and still generation-check the result before selecting it.
func (s Store) Prepare(ctx context.Context, target Target, slug string) (*Artifact, error) {
	return s.prepare(ctx, target, slug, nil)
}

// PrepareRevision rejects a different source revision before handing its bytes
// to the compiler, even if the source changed while waiting for the cache lock.
func (s Store) PrepareRevision(ctx context.Context, target Target, slug string, expected [32]byte) (*Artifact, error) {
	return s.prepare(ctx, target, slug, &expected)
}

func (s Store) prepare(ctx context.Context, target Target, slug string, expected *[32]byte) (*Artifact, error) {
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("invalid theme slug %q", slug)
	}
	root, err := openStoreRoot(s.Cache, s.Sources, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// The stable directory inode serializes preparation and eviction even when
	// CLI and daemon race. No lock file or intermediate is visible to renderers.
	lock, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := waitFlock(ctx, lock, syscall.LOCK_EX); err != nil {
		return nil, err
	}
	source, err := s.ReadSource(slug)
	if err != nil {
		if expected != nil {
			return nil, fmt.Errorf("%w: %w", ErrSourceChanged, err)
		}
		return nil, err
	}
	revision := sha256.Sum256(source)
	if expected != nil && revision != *expected {
		return nil, ErrSourceChanged
	}
	wrapped, name, err := assembleNamed(target, slug+".frag", source)
	if err != nil {
		return nil, err
	}
	steps, err := compilerSteps(target)
	if err != nil {
		return nil, err
	}
	digest, err := artifactDigest(ctx, target, source, wrapped, steps)
	if err != nil {
		return nil, err
	}
	leaf := slug + "." + digest + "." + string(target)
	ensureCurrent := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := s.ReadSource(slug)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrSourceChanged, err)
		}
		if !bytes.Equal(current, source) {
			return ErrSourceChanged
		}
		return nil
	}
	if a, err := pinArtifact(ctx, root, leaf); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			if err := ensureCurrent(); err != nil {
				a.Close()
				return nil, err
			}
			a.revision = revision
		}
		return a, err
	}

	data, err := compileWrapped(ctx, steps, name, wrapped)
	if err != nil {
		return nil, err
	}
	actual, err := artifactDigest(ctx, target, source, wrapped, steps)
	if err != nil {
		return nil, err
	}
	if actual != digest {
		return nil, fmt.Errorf("theme compiler changed during preparation; try again")
	}
	if err := ensureCurrent(); err != nil {
		return nil, err
	}
	if err := pruneCache(root); err != nil {
		return nil, err
	}
	if err := ensureCurrent(); err != nil {
		return nil, err
	}
	if err := publishNew(root, leaf, data); err != nil {
		return nil, err
	}
	if err := ensureCurrent(); err != nil {
		return nil, err
	}
	a, err := pinArtifact(ctx, root, leaf)
	if err == nil {
		a.revision = revision
	}
	return a, err
}

// CheckPreparedSource rechecks a Prepare result at the point a choice is saved.
func (s Store) CheckPreparedSource(slug string, artifact *Artifact) error {
	revision, err := s.SourceRevision(slug)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSourceChanged, err)
	}
	if artifact.revision != revision {
		return ErrSourceChanged
	}
	return nil
}

func artifactDigest(ctx context.Context, target Target, source, wrapped []byte, steps []compilerStep) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "cantrip/v1\x00%s\x00%x\x00%x\x00", target, sha256.Sum256(source), sha256.Sum256(wrapped))
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		file, err := os.OpenFile(step.tool, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", fmt.Errorf("theme compiler identity: %w", err)
		}
		info, err := file.Stat()
		if err == nil && !info.Mode().IsRegular() {
			err = fmt.Errorf("%s is not a regular executable", step.tool)
		}
		binary := sha256.New()
		if err == nil {
			_, err = io.Copy(binary, file)
		}
		file.Close()
		if err != nil {
			return "", fmt.Errorf("theme compiler identity: %w", err)
		}
		fmt.Fprintf(h, "%s\x00%x\x00%d\x00%s\x00%s\x00", step.tool, binary.Sum(nil), info.ModTime().UnixNano(), step.output, strings.Join(step.args, "\x00"))
	}
	return fmt.Sprintf("%x", h.Sum(nil)), ctx.Err()
}

func openCached(root *os.Root, leaf string) (*os.File, os.FileInfo, error) {
	file, info, err := openRegular(root, leaf)
	if err != nil {
		return nil, nil, err
	}
	if !privateMode(info, 0600) || info.Size() <= 0 || info.Size() > maxArtifactBytes {
		file.Close()
		return nil, nil, fmt.Errorf("%s must be a nonempty 0600 theme artifact of at most %d bytes", leaf, maxArtifactBytes)
	}
	return file, info, nil
}

func pinArtifact(ctx context.Context, root *os.Root, leaf string) (*Artifact, error) {
	file, info, err := openCached(root, leaf)
	if err != nil {
		return nil, err
	}
	if err := waitFlock(ctx, file, syscall.LOCK_SH); err != nil {
		file.Close()
		return nil, err
	}
	// A pruner could have removed the name before the shared lock was taken.
	current, err := root.Lstat(leaf)
	if err == nil && !os.SameFile(info, current) {
		err = fmt.Errorf("%s changed while pinning it", leaf)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	a := &Artifact{Leaf: leaf, file: file}
	a.refs.Store(1)
	return a, nil
}

func waitFlock(ctx context.Context, file *os.File, flag int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := syscall.Flock(int(file.Fd()), flag|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func pruneCache(root *os.Root) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var artifacts []os.FileInfo
	for _, entry := range entries {
		leaf := entry.Name()
		staged := publishTempRE.MatchString(leaf)
		if !entry.Type().IsRegular() || (!staged && !artifactLeafRE.MatchString(leaf)) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !privateMode(info, 0600) {
			continue
		}
		if staged {
			// Only this locked publisher uses the staging namespace in the cache.
			if err := root.Remove(leaf); err != nil {
				return err
			}
			continue
		}
		artifacts = append(artifacts, info)
	}
	slices.SortStableFunc(artifacts, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	remaining := len(artifacts)
	for _, entry := range artifacts {
		if remaining < maxCachedArtifacts {
			return nil
		}
		file, info, err := openRegular(root, entry.Name())
		if err != nil {
			continue
		}
		if os.SameFile(info, entry) && syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			if err := root.Remove(entry.Name()); err == nil {
				remaining--
			}
		}
		file.Close()
	}
	if remaining >= maxCachedArtifacts {
		return fmt.Errorf("theme cache is full; no cached artifacts available for eviction")
	}
	return nil
}
