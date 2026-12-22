package themes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	thumbnailVersion     = 1
	thumbnailDirectory   = "thumbnails"
	maxCachedThumbnails  = 64
	thumbnailBudget      = 30 * time.Second
	thumbnailRetryDelay  = 30 * time.Second
	thumbnailPending     = ".pending"
	maxThumbnailMetadata = 8 * maxDiagnostics // Includes worst-case JSON escaping.
)

var thumbnailLeafRE = regexp.MustCompile(`^[a-f0-9]{64}\.(png|json)$`)

type ThumbnailRef struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type ThumbnailResult struct {
	Version int `json:"version"`
	ThumbnailRef
	Status     string `json:"status"`
	Path       string `json:"path,omitempty"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

func (ref ThumbnailRef) result(status, diagnostic string) ThumbnailResult {
	return ThumbnailResult{Version: thumbnailVersion, ThumbnailRef: ref, Status: status, Diagnostic: diagnostic}
}

// ThumbnailSourceError reports an unreadable discovered source, without granting a renderable revision.
func ThumbnailSourceError(id string, err error) ThumbnailResult {
	return ThumbnailRef{ID: id}.result("failed_check", fmt.Sprintf("%v; fix the source and refresh the gallery", err))
}

func CustomThumbnail(id string, revision [32]byte) ThumbnailRef {
	return ThumbnailRef{ID: id, Revision: hex.EncodeToString(revision[:])}
}

func ThumbnailRevisionValid(revision string) bool {
	return len(revision) == sha256.Size*2 && strings.Trim(revision, "0123456789abcdef") == ""
}

// ThumbnailCache shares the installed render protocol, but never shares compiler staging or locks.
type ThumbnailCache struct {
	store                  Store
	helper, packagedShader string
	packageID, recipeID    [32]byte
}

func (s Store) Thumbnails(helper, packagedShader string) ThumbnailCache {
	recipe, _ := json.Marshal(renderRecipe())
	wrapper, _ := Assemble(NativeTarget(), nil)
	return ThumbnailCache{s, helper, packagedShader, packagedShaderIdentity(packagedShader), sha256.Sum256(append(recipe, wrapper...))}
}

func packagedShaderIdentity(path string) [32]byte {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return [32]byte{}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxArtifactBytes {
		return [32]byte{}
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(file, maxArtifactBytes+1)); err != nil || n > maxArtifactBytes {
		return [32]byte{}
	}
	return [32]byte(h.Sum(nil))
}

func (c ThumbnailCache) BuiltinThumbnail(id string) ThumbnailRef {
	source, err := BuiltinSource(id)
	if err != nil {
		return ThumbnailRef{ID: id}
	}
	return ThumbnailRef{ID: id, Revision: fmt.Sprintf("%x", sha256.Sum256(append(source, c.packageID[:]...)))}
}

func (c ThumbnailCache) key(ref ThumbnailRef) string {
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "cantrip-thumbnail/%d\x00%s\x00%s\x00%s\x00%x\x00%x", thumbnailVersion, ref.ID, ref.Revision, NativeTarget(), c.recipeID, c.packageID)))
}

func (c ThumbnailCache) current(ref ThumbnailRef) bool {
	if !ThumbnailRevisionValid(ref.Revision) || packagedShaderIdentity(c.packagedShader) != c.packageID {
		return false
	}
	if slug, custom := CustomSlug(ref.ID); custom {
		revision, err := c.store.SourceRevision(slug)
		return err == nil && ref == CustomThumbnail(ref.ID, revision)
	}
	return ref == c.BuiltinThumbnail(ref.ID)
}

func (c ThumbnailCache) open(create bool) (*os.Root, error) {
	parent, err := openStoreRoot(c.store.Cache, c.store.Sources, create)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if create {
		if err := parent.Mkdir(thumbnailDirectory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	root, err := openDirectoryLeaf(parent, thumbnailDirectory)
	if err != nil {
		return nil, err
	}
	if info, err := root.Stat("."); err != nil || !privateMode(info, 0700) {
		root.Close()
		return nil, errors.New("thumbnail cache must be owned by you with mode 0700")
	}
	return root, nil
}

// Status is passive: it never creates cache entries, prepares artifacts, or draws.
func (c ThumbnailCache) Status(ref ThumbnailRef) ThumbnailResult {
	if root, err := c.open(false); err == nil {
		defer root.Close()
		key := c.key(ref)
		if pending, err := readThumbnailFile(root, thumbnailPending, 64); err == nil && string(pending) == key {
			if lock, err := root.Open("."); err == nil {
				defer lock.Close()
				if errors.Is(syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
					return ref.result("pending", "")
				}
			}
		}
		if result, _, ok := readThumbnail(root, key, ref); ok {
			return result
		}
	}
	return ref.result("unchecked", "")
}

// Render may wait behind another process. The private directory lock keeps at most
// one draw in flight and deduplicates work for the same key across processes.
func (c ThumbnailCache) Render(ctx context.Context, ref ThumbnailRef, allowCustom, retry bool) ThumbnailResult {
	obsolete := ref.result("obsolete", "theme changed or was removed; refresh the gallery")
	if !c.current(ref) {
		return obsolete
	}
	var expected *[32]byte
	if _, custom := CustomSlug(ref.ID); custom {
		if !allowCustom {
			return c.Status(ref)
		}
		decoded, _ := hex.DecodeString(ref.Revision)
		revision := [32]byte(decoded)
		expected = &revision
	}
	ctx, cancel := context.WithTimeout(ctx, thumbnailBudget)
	defer cancel()
	started := time.Now()
	unavailable := func(err error) ThumbnailResult {
		return ref.result("unavailable_renderer", fmt.Sprintf("%v; check the renderer dependencies and retry", err))
	}
	root, err := c.open(true)
	if err != nil {
		return unavailable(err)
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return unavailable(err)
	}
	defer lock.Close()
	if err := waitFlock(ctx, lock, syscall.LOCK_EX); err != nil {
		return unavailable(err)
	}
	if !c.current(ref) {
		return obsolete
	}
	key := c.key(ref)
	if result, checked, ok := readThumbnail(root, key, ref); ok &&
		(result.Status == "ready" || checked.After(started) || !retry && (result.Status == "failed_check" || time.Since(checked) < thumbnailRetryDelay)) {
		return result
	}
	_ = publishThemeFile(root, ".cantrip-", thumbnailPending, []byte(key), root.Rename)
	defer root.Remove(thumbnailPending)
	strip, err := c.store.renderPNGRevision(ctx, c.helper, ref.ID, expected)
	if errors.Is(err, ErrSourceChanged) || !c.current(ref) {
		return obsolete
	}
	var result ThumbnailResult
	if err != nil {
		result = unavailable(err)
		if errors.Is(err, errThemeCheck) {
			result = ref.result("failed_check", fmt.Sprintf("%v; run `cantrip theme check %s` or retry the draw", err, ref.ID))
		}
	} else {
		result = ref.result("ready", "")
	}
	if ctx.Err() == nil {
		if err := publishThumbnail(root, key, &result, strip); err != nil {
			return unavailable(fmt.Errorf("cannot publish thumbnail: %w", err))
		}
	}
	if !c.current(ref) {
		return obsolete
	}
	if err := ctx.Err(); err != nil {
		return unavailable(err)
	}
	return result
}

// Export preserves normal render semantics. A completed explicit draw can also
// populate the still cache; cache contention or failure never affects the export.
func (c ThumbnailCache) Export(ctx context.Context, id, path string) error {
	var expected *[32]byte
	ref := c.BuiltinThumbnail(id)
	if slug, custom := CustomSlug(id); custom {
		rev, err := c.store.SourceRevision(slug)
		if err != nil {
			return fmt.Errorf("render %s: %w", id, err)
		}
		expected, ref = &rev, CustomThumbnail(id, rev)
	}
	strip, err := c.store.renderPNGFile(ctx, c.helper, id, path, expected)
	if err != nil {
		return err
	}
	if ctx.Err() != nil || !c.current(ref) {
		return nil
	}
	// A standalone built-in export remains cache-free on a fresh installation.
	// Custom exports have already opened the compiler cache during preparation.
	parent, err := openStoreRoot(c.store.Cache, c.store.Sources, false)
	if err != nil {
		return nil
	}
	parent.Close()
	root, err := c.open(true)
	if err != nil {
		return nil
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		key := c.key(ref)
		if cached, _, ok := readThumbnail(root, key, ref); !ok || cached.Status != "ready" {
			result := ref.result("ready", "")
			_ = publishThumbnail(root, key, &result, strip)
		}
	}
	return nil
}

type cachedThumbnail struct {
	Status     string `json:"status"`
	Diagnostic string `json:"diagnostic,omitempty"`
	Digest     string `json:"digest,omitempty"`
}

func readThumbnail(root *os.Root, key string, ref ThumbnailRef) (ThumbnailResult, time.Time, bool) {
	data, err := readThumbnailFile(root, key+".json", maxThumbnailMetadata)
	var entry cachedThumbnail
	if err != nil || json.Unmarshal(data, &entry) != nil {
		return ThumbnailResult{}, time.Time{}, false
	}
	info, err := root.Lstat(key + ".json")
	if err != nil {
		return ThumbnailResult{}, time.Time{}, false
	}
	result := ref.result(entry.Status, entry.Diagnostic)
	switch entry.Status {
	case "ready":
		leaf := key + ".png"
		data, err := readThumbnailFile(root, leaf, maxRenderPNG)
		if err != nil || entry.Digest != fmt.Sprintf("%x", sha256.Sum256(data)) {
			return ThumbnailResult{}, time.Time{}, false
		}
		result.Path = filepath.Join(root.Name(), leaf)
	case "failed_check", "unavailable_renderer":
		if entry.Diagnostic == "" {
			return ThumbnailResult{}, time.Time{}, false
		}
	default:
		return ThumbnailResult{}, time.Time{}, false
	}
	return result, info.ModTime(), true
}

func readThumbnailFile(root *os.Root, leaf string, limit int64) ([]byte, error) {
	file, info, err := openRegular(root, leaf)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if !privateMode(info, 0600) || info.Size() > limit {
		return nil, errors.New("invalid thumbnail cache file")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errors.New("oversized thumbnail cache file")
	}
	return data, err
}

func publishThumbnail(root *os.Root, key string, result *ThumbnailResult, strip []byte) error {
	if err := pruneThumbnails(root, key); err != nil {
		return err
	}
	entry := cachedThumbnail{Status: result.Status, Diagnostic: result.Diagnostic}
	if result.Status == "ready" {
		img, err := png.Decode(bytes.NewReader(strip))
		if err != nil {
			return err
		}
		still := image.NewNRGBA(image.Rect(0, 0, renderWidth, renderHeight))
		draw.Draw(still, still.Bounds(), img, image.Pt(renderWidth, 0), draw.Src)
		var data bytes.Buffer
		if err := png.Encode(&data, still); err != nil {
			return err
		}
		if err := publishThemeFile(root, ".cantrip-", key+".png", data.Bytes(), root.Rename); err != nil {
			return err
		}
		entry.Digest = fmt.Sprintf("%x", sha256.Sum256(data.Bytes()))
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if err := publishThemeFile(root, ".cantrip-", key+".json", data, root.Rename); err != nil {
		return err
	}
	if result.Status == "ready" {
		result.Path = filepath.Join(root.Name(), key+".png")
	}
	return nil
}

func pruneThumbnails(root *os.Root, replacing string) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	var records []os.FileInfo
	for _, entry := range entries {
		leaf := entry.Name()
		if !entry.Type().IsRegular() {
			continue
		}
		if publishTempRE.MatchString(leaf) {
			if err := root.Remove(leaf); err != nil {
				return err
			}
		} else if thumbnailLeafRE.MatchString(leaf) {
			key := strings.TrimSuffix(leaf, filepath.Ext(leaf))
			if filepath.Ext(leaf) == ".json" && key != replacing {
				if info, err := entry.Info(); err == nil {
					records = append(records, info)
				}
			} else if filepath.Ext(leaf) == ".png" {
				if _, err := root.Lstat(key + ".json"); key == replacing || errors.Is(err, os.ErrNotExist) {
					if err := root.Remove(leaf); err != nil {
						return err
					}
				}
			}
		}
	}
	slices.SortStableFunc(records, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, old := range records[:max(0, len(records)-maxCachedThumbnails+1)] {
		if err := root.Remove(old.Name()); err != nil {
			return err
		}
		if err := root.Remove(strings.TrimSuffix(old.Name(), ".json") + ".png"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
