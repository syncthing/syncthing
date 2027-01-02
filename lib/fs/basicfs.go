// Copyright (C) 2016 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/syncthing/syncthing/lib/build"
)

const FilesystemTypeBasic FilesystemType = "basic"

var (
	errInvalidFilenameWindowsSpacePeriod  = errors.New("name is invalid, must not end in space or period on Windows")
	errInvalidFilenameWindowsReservedName = errors.New("name is invalid, contains Windows reserved name")
	errInvalidFilenameWindowsReservedChar = errors.New("name is invalid, contains Windows reserved character")
	errTraversingSymlink                  = errors.New("traversing symlink")
)

type OptionJunctionsAsDirs struct{}

func (*OptionJunctionsAsDirs) apply(fs Filesystem) Filesystem {
	if basic, ok := fs.(*BasicFilesystem); !ok {
		slog.Warn("WithJunctionsAsDirs must only be used with FilesystemTypeBasic")
	} else {
		basic.junctionsAsDirs = true
	}
	return fs
}

func (*OptionJunctionsAsDirs) String() string {
	return "junctionsAsDirs"
}

// The BasicFilesystem implements all aspects by delegating to package os.
// Paths are relative to the root. On Windows, JunctionsAsDirs allows
// following junctions to targets outside the root.
type BasicFilesystem struct {
	rootPath        string
	junctionsAsDirs bool
	options         []Option
	userCache       *userCache
	groupCache      *groupCache
}

// filesystemRoot is the subset of os.Root used by BasicFilesystem.
type filesystemRoot interface {
	Chmod(string, os.FileMode) error
	Chtimes(string, time.Time, time.Time) error
	Lchown(string, int, int) error
	Lstat(string) (os.FileInfo, error)
	Mkdir(string, os.FileMode) error
	MkdirAll(string, os.FileMode) error
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Readlink(string) (string, error)
	Remove(string) error
	RemoveAll(string) error
	Rename(string, string) error
	Symlink(string, string) error
}
type (
	userCache  = valueCache[string, *user.User]
	groupCache = valueCache[string, *user.Group]
)

func init() {
	RegisterFilesystemType(FilesystemTypeBasic, func(root string, opts ...Option) (Filesystem, error) {
		return newBasicFilesystem(root, opts...), nil
	})
}

func newBasicFilesystem(root string, opts ...Option) *BasicFilesystem {
	if root == "" {
		root = "." // Otherwise "" becomes "/" below
	}

	// The reason it's done like this:
	// C:          ->  C:\            ->  C:\        (issue that this is trying to fix)
	// C:\somedir  ->  C:\somedir\    ->  C:\somedir
	// C:\somedir\ ->  C:\somedir\    ->  C:\somedir
	// This way in the tests, we get away without OS specific separators
	// in the test configs.
	sep := string(filepath.Separator)
	root = filepath.Clean(filepath.Dir(root + sep))

	// Attempt tilde expansion; leave unchanged in case of error
	if path, err := ExpandTilde(root); err == nil {
		root = path
	}

	// Attempt absolutification; leave unchanged in case of error
	if !filepath.IsAbs(root) {
		// Abs() looks like a fairly expensive syscall on Windows, while
		// IsAbs() is a whole bunch of string mangling. I think IsAbs() may be
		// somewhat faster in the general case, hence the outer if...
		if path, err := filepath.Abs(root); err == nil {
			root = path
		}
	}

	// Attempt to enable long filename support on Windows. We may still not
	// have an absolute path here if the previous steps failed.
	if build.IsWindows {
		root = longFilenameSupport(root)
	}

	fs := &BasicFilesystem{
		rootPath:   root,
		options:    opts,
		userCache:  newValueCache(time.Hour, user.LookupId),
		groupCache: newValueCache(time.Hour, user.LookupGroupId),
	}

	for _, opt := range opts {
		opt.apply(fs)
	}
	return fs
}

func (f *BasicFilesystem) withOSRoot(fn func(filesystemRoot) error) error {
	root, ret, err := globalOSRootCache.take(f.rootPath)
	if err != nil {
		return err
	}
	defer ret()
	return fn(root)
}

func (f *BasicFilesystem) rooted(name string) (string, error) {
	return rooted(name, f.rootPath)
}

func rooted(name, prefix string) (string, error) {
	if prefix == "" {
		return "", errPathInvalid
	}
	name, err := Canonicalize(name)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(prefix, name)
	if _, err := filepath.Rel(prefix, joined); err != nil {
		return "", err
	}
	return joined, nil
}

func (f *BasicFilesystem) Chmod(name string, mode FileMode) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.Chmod(name, os.FileMode(mode))
	})
}

func (f *BasicFilesystem) Chtimes(name string, atime time.Time, mtime time.Time) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.Chtimes(name, atime, mtime)
	})
}

func (f *BasicFilesystem) Mkdir(name string, perm FileMode) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.Mkdir(name, os.FileMode(perm))
	})
}

// MkdirAll creates a directory named path, along with any necessary parents,
// and returns nil, or else returns an error.
// The permission bits perm are used for all directories that MkdirAll creates.
// If path is already a directory, MkdirAll does nothing and returns nil.
func (f *BasicFilesystem) MkdirAll(path string, perm FileMode) error {
	opened := false
	mkdir := func(root filesystemRoot) error {
		opened = true
		return root.MkdirAll(path, os.FileMode(perm))
	}
	err := f.withRoot(mkdir)
	if !opened && errors.Is(err, os.ErrNotExist) {
		if !filepath.IsLocal(path) {
			return errPathTraversingUpwards
		}
		if err := os.MkdirAll(f.rootPath, os.FileMode(perm)); err != nil {
			return err
		}
		return f.withRoot(mkdir)
	}
	return err
}

func (f *BasicFilesystem) Lstat(name string) (FileInfo, error) {
	fi, err := f.underlyingLstat(name)
	if err != nil {
		return nil, err
	}
	return basicFileInfo{fi}, err
}

func (f *BasicFilesystem) RemoveAll(name string) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.RemoveAll(name)
	})
}

func (f *BasicFilesystem) Rename(oldpath, newpath string) error {
	return f.withRoot(func(root filesystemRoot) error {
		return root.Rename(oldpath, newpath)
	})
}

func (f *BasicFilesystem) Stat(name string) (FileInfo, error) {
	// Stat/Lstat are fast system calls, and we need to keep them that way,
	// because we do it thousands and millions of times while scanning.
	// (*os.Root).Stat/Lstat is orders of magnitude slower than standard
	// OS package, because it traverses the whole directory chain using
	// openAt. We can't afford that, so for these calls specifically we do
	// the quicker lexicographic-only patch check and then use the standard
	// OS call.
	name, err := f.rooted(name)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	return basicFileInfo{fi}, err
}

func (f *BasicFilesystem) DirNames(name string) ([]string, error) {
	// For the same reason as Stat/Lstat, we take a shortcut here and use a
	// slightly fast-and-loose name comparison and regular file open instead
	// of going through os.Root.
	name, err := f.rooted(name)
	if err != nil {
		return nil, err
	}
	var fd *os.File
	if name == f.rootPath {
		// The configured root may itself be a symlink.
		fd, err = os.OpenFile(name, OptReadOnly, 0o777)
	} else {
		// Other paths should not be symlinks.
		fd, err = os.OpenFile(name, OptReadOnly|optNoFollow, 0o777)
	}
	if err != nil {
		return nil, err
	}
	defer fd.Close()

	names, err := fd.Readdirnames(-1)
	if err != nil {
		return nil, err
	}

	return names, nil
}

// Open opens the file for reading, while not following symlinks.
func (f *BasicFilesystem) Open(name string) (File, error) {
	// (*os.Root).OpenFile doesn't honour O_NOFOLLOW so we fake it here;
	// check before opening that it's a normal file, and after opening that
	// it's still the same file as when we checked.

	info, err := f.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&ModeSymlink != 0 {
		return nil, errTraversingSymlink
	}
	fd, err := f.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	opened, err := fd.Stat()
	if err != nil {
		fd.Close()
		return nil, err
	}
	if !f.SameFile(info, opened) {
		fd.Close()
		return nil, errTraversingSymlink
	}
	return fd, nil
}

func (f *BasicFilesystem) OpenFile(name string, flags int, mode FileMode) (File, error) {
	var fd *os.File
	err := f.withRoot(func(root filesystemRoot) error {
		var err error
		fd, err = openFile(root, name, flags, os.FileMode(mode))
		return err
	})
	if err != nil {
		return nil, err
	}
	return basicFile{fd, name}, err
}

// Create opens a file for writing, creating it as required. On Unix
// it refuses to follow a symlink at the final path component.
func (f *BasicFilesystem) Create(name string) (File, error) {
	return f.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666)
}

func (*BasicFilesystem) Walk(_ string, _ WalkFunc) error {
	// implemented in WalkFilesystem
	return errors.New("not implemented")
}

func (f *BasicFilesystem) Usage() (Usage, error) {
	u, err := disk.Usage(f.rootPath)
	if err != nil {
		return Usage{}, err
	}
	return Usage{
		Free:  u.Free,
		Total: u.Total,
	}, nil
}

func (*BasicFilesystem) Type() FilesystemType {
	return FilesystemTypeBasic
}

func (f *BasicFilesystem) URI() string {
	return strings.TrimPrefix(f.rootPath, `\\?\`)
}

func (f *BasicFilesystem) Options() []Option {
	return f.options
}

func (*BasicFilesystem) SameFile(fi1, fi2 FileInfo) bool {
	// Like os.SameFile, we always return false unless fi1 and fi2 were created
	// by this package's Stat/Lstat method.
	f1, ok1 := fi1.(basicFileInfo)
	f2, ok2 := fi2.(basicFileInfo)
	if !ok1 || !ok2 {
		return false
	}

	return os.SameFile(f1.osFileInfo(), f2.osFileInfo())
}

func (*BasicFilesystem) underlying() (Filesystem, bool) {
	return nil, false
}

// basicFile implements the fs.File interface on top of an os.File
type basicFile struct {
	*os.File

	name string
}

func (f basicFile) Name() string {
	return f.name
}

func (f basicFile) Stat() (FileInfo, error) {
	info, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	return basicFileInfo{info}, nil
}

// basicFileInfo implements the fs.FileInfo interface on top of an os.FileInfo.
type basicFileInfo struct {
	os.FileInfo
}

func (e basicFileInfo) IsSymlink() bool {
	// Must use basicFileInfo.Mode() because it may apply magic.
	return e.Mode()&ModeSymlink != 0
}

func (e basicFileInfo) IsRegular() bool {
	// Must use basicFileInfo.Mode() because it may apply magic.
	return e.Mode()&ModeType == 0
}

// longFilenameSupport adds the necessary prefix to the path to enable long
// filename support on windows if necessary.
// This does NOT check the current system, i.e. will also take effect on unix paths.
func longFilenameSupport(path string) string {
	if filepath.IsAbs(path) && !strings.HasPrefix(path, `\\`) {
		return `\\?\` + path
	}
	return path
}

type WatchEventOutsideRootError struct{ msg string }

func (e *WatchEventOutsideRootError) Error() string {
	return e.msg
}

func (f *BasicFilesystem) newErrWatchEventOutsideRoot(absPath string, roots []string) *WatchEventOutsideRootError {
	return &WatchEventOutsideRootError{fmt.Sprintf("Watching for changes encountered an event outside of the filesystem root: f.root==%v, roots==%v, path==%v. This should never happen, please report this message to forum.syncthing.net.", f.rootPath, roots, absPath)}
}
