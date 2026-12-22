package themes

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

//go:embed author-kit/AGENTS.md
var authorKitInstructions []byte

const (
	authorKitDir       = "cantrip"
	authorKitOwnerLeaf = ".cantrip-owned"
	authorKitOwner     = "cantrip theme author kit\n"
)

// RefreshAuthorKit repairs only known assets under the managed directory. It
// does not write the user's top-level README or participate in discovery.
func (s Store) RefreshAuthorKit(ctx context.Context) error {
	root, err := openStoreRoot(s.Sources, s.Cache, true)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := root.Open(".")
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := waitFlock(ctx, lock, syscall.LOCK_EX); err != nil {
		return fmt.Errorf("%s: waiting for another kit refresh: %w", filepath.Join(s.Sources, authorKitDir), err)
	}
	kit, err := openAuthorKitDir(root, authorKitDir)
	if err != nil {
		return err
	}
	defer kit.Close()
	examples, err := openAuthorKitDir(kit, "builtin")
	if err != nil {
		return err
	}
	defer examples.Close()
	if err := refreshAuthorKitFiles(kit, []authorKitFile{{"AGENTS.md", authorKitInstructions}, {"spec.md", []byte(Spec())}}); err != nil {
		return err
	}
	files := make([]authorKitFile, 0, len(renderOrder))
	for _, id := range renderOrder {
		source, err := BuiltinSource(id)
		if err != nil {
			return err
		}
		files = append(files, authorKitFile{id + ".frag", source})
	}
	return refreshAuthorKitFiles(examples, files)
}

func openAuthorKitDir(parent *os.Root, leaf string) (_ *os.Root, err error) {
	path := filepath.Join(parent.Name(), leaf)
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", path, err)
		}
	}()
	mkdirErr := parent.Mkdir(leaf, 0700)
	if mkdirErr != nil && !errors.Is(mkdirErr, os.ErrExist) {
		return nil, mkdirErr
	}
	root, err := openDirectoryLeaf(parent, leaf)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			root.Close()
		}
	}()
	info, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if !privateMode(info, 0700) {
		return nil, fmt.Errorf("directory must be owned by you with mode 0700")
	}
	if mkdirErr == nil {
		// Only the creator may mark a directory. If interrupted before marking,
		// leave even an empty directory unowned rather than guessing on retry.
		if err := publishNew(root, authorKitOwnerLeaf, []byte(authorKitOwner)); err != nil {
			return nil, err
		}
	}
	marker, _, err := readAuthorKitFile(root, authorKitOwnerLeaf, len(authorKitOwner))
	if err != nil || string(marker) != authorKitOwner {
		return nil, fmt.Errorf("directory has no valid Cantrip ownership marker")
	}
	return root, nil
}

type authorKitFile struct {
	leaf string
	data []byte
}

func refreshAuthorKitFiles(root *os.Root, files []authorKitFile) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, file := range files {
		var err error
		if !slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == file.leaf }) {
			// An alias on a case-insensitive filesystem or a new entry must not be replaced.
			err = publishNew(root, file.leaf, file.data)
		} else {
			err = refreshAuthorKitFile(root, file)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Join(root.Name(), file.leaf), err)
		}
	}
	return nil
}

func refreshAuthorKitFile(root *os.Root, file authorKitFile) error {
	current, info, err := readAuthorKitFile(root, file.leaf, len(file.data))
	if err != nil {
		return err
	}
	if bytes.Equal(current, file.data) {
		return nil
	}
	return publishThemeFile(root, ".cantrip-", file.leaf, file.data, func(staged, leaf string) error {
		now, err := root.Lstat(leaf)
		if err != nil {
			return err
		}
		if !os.SameFile(info, now) || !privateMode(now, 0600) {
			return fmt.Errorf("file changed during refresh")
		}
		// Replace the directory entry, never truncate the old inode: even our
		// own interrupted no-replace publication can leave it hard-linked.
		return root.Rename(staged, leaf)
	})
}

func readAuthorKitFile(root *os.Root, leaf string, size int) ([]byte, os.FileInfo, error) {
	file, info, err := openRegular(root, leaf)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	if !privateMode(info, 0600) {
		return nil, nil, fmt.Errorf("file must be owned by you with mode 0600")
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(size)+1))
	return data, info, err
}
