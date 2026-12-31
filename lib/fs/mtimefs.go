// Copyright (C) 2016 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"time"
)

// The database is where we store the virtual mtimes
type database interface {
	GetMtime(folder, name string) (ondisk, virtual time.Time)
	PutMtime(folder, name string, ondisk, virtual time.Time) error
	DeleteMtime(folder, name string) error
}

type mtimeFS struct {
	Filesystem

	chtimes         func(string, time.Time, time.Time) error
	db              database
	folderID        string
	caseInsensitive bool
}

type MtimeFSOption func(*mtimeFS)

func WithCaseInsensitivity(v bool) MtimeFSOption {
	return func(f *mtimeFS) {
		f.caseInsensitive = v
	}
}

type optionMtime struct {
	db       database
	folderID string
	options  []MtimeFSOption
}

// NewMtimeOption makes any filesystem provide nanosecond mtime precision,
// regardless of what shenanigans the underlying filesystem gets up to.
func NewMtimeOption(db database, folderID string, options ...MtimeFSOption) Option {
	return &optionMtime{
		db:       db,
		folderID: folderID,
		options:  options,
	}
}

func (o *optionMtime) apply(fs Filesystem) Filesystem {
	f := &mtimeFS{
		Filesystem: fs,
		chtimes:    fs.Chtimes, // for mocking it out in the tests
		db:         o.db,
		folderID:   o.folderID,
	}
	for _, opt := range o.options {
		opt(f)
	}
	return f
}

func (*optionMtime) String() string {
	return "mtime"
}

func (f *mtimeFS) Chtimes(name string, atime, mtime time.Time) error {
	// Do a normal Chtimes call, don't care if it succeeds or not.
	_ = f.chtimes(name, atime, mtime)

	// Stat the file to see what happened. Here we *do* return an error,
	// because it might be "does not exist" or similar.
	info, err := f.Filesystem.Lstat(name)
	if err != nil {
		return err
	}

	f.save(name, info.ModTime(), mtime)
	return nil
}

func (f *mtimeFS) Stat(name string) (FileInfo, error) {
	info, err := f.Filesystem.Stat(name)
	if err != nil {
		return nil, err
	}

	if virtual, ok := f.virtualMtime(name, info.ModTime()); ok {
		info = mtimeFileInfo{
			FileInfo: info,
			mtime:    virtual,
		}
	}

	return info, nil
}

func (f *mtimeFS) Lstat(name string) (FileInfo, error) {
	info, err := f.Filesystem.Lstat(name)
	if err != nil {
		return nil, err
	}

	if virtual, ok := f.virtualMtime(name, info.ModTime()); ok {
		info = mtimeFileInfo{
			FileInfo: info,
			mtime:    virtual,
		}
	}

	return info, nil
}

func (f *mtimeFS) Create(name string) (File, error) {
	fd, err := f.Filesystem.Create(name)
	if err != nil {
		return nil, err
	}
	return mtimeFile{fd, f}, nil
}

func (f *mtimeFS) Remove(name string) error {
	if err := f.Filesystem.Remove(name); err != nil {
		return err
	}
	// The file is gone, so the virtual mtime mapping is meaningless. Remove
	// it so it can't be mistakenly applied to a future file with the same
	// name whose on-disk timestamp happens to coincide.
	f.delete(name)
	return nil
}

func (f *mtimeFS) Rename(oldname, newname string) error {
	if err := f.Filesystem.Rename(oldname, newname); err != nil {
		return err
	}
	// A rename doesn't change the modification time, so the virtual mtime
	// mapping follows the file to its new name. This preserves nanosecond
	// precision across renames and avoids leaving a stale mapping behind
	// under the old name.
	ondisk, virtual := f.load(oldname)
	f.delete(oldname)
	if virtual.IsZero() {
		// No remapping was needed for the source, so the destination must
		// not inherit any stale mapping from a previous file with that name.
		f.delete(newname)
	} else {
		f.save(newname, ondisk, virtual)
	}
	return nil
}

func (f *mtimeFS) Open(name string) (File, error) {
	fd, err := f.Filesystem.Open(name)
	if err != nil {
		return nil, err
	}
	return mtimeFile{fd, f}, nil
}

func (f *mtimeFS) OpenFile(name string, flags int, mode FileMode) (File, error) {
	fd, err := f.Filesystem.OpenFile(name, flags, mode)
	if err != nil {
		return nil, err
	}
	return mtimeFile{fd, f}, nil
}

func (f *mtimeFS) underlying() (Filesystem, bool) {
	return f.Filesystem, true
}

func (f *mtimeFS) save(name string, ondisk, virtual time.Time) {
	if f.caseInsensitive {
		name = UnicodeLowercaseNormalized(name)
	}

	if ondisk.Equal(virtual) {
		// If the virtual time and the real on disk time are equal we don't
		// need to store anything.
		_ = f.db.DeleteMtime(f.folderID, name)
		return
	}

	_ = f.db.PutMtime(f.folderID, name, ondisk, virtual)
}

func (f *mtimeFS) delete(name string) {
	if f.caseInsensitive {
		name = UnicodeLowercaseNormalized(name)
	}
	_ = f.db.DeleteMtime(f.folderID, name)
}

func (f *mtimeFS) load(name string) (ondisk, virtual time.Time) {
	if f.caseInsensitive {
		name = UnicodeLowercaseNormalized(name)
	}

	return f.db.GetMtime(f.folderID, name)
}

// The coarsest timestamp granularity we expect to encounter. FAT stores
// timestamps with two-second granularity; most other filesystems are at least
// as precise as one second.
const maxMtimeGranularity = 2 * time.Second

// virtualMtime returns the stored virtual modification time for the named
// file, if the stored mapping still applies to the given on-disk
// modification time.
//
// Normally the on-disk time must match the time recorded when the mapping was
// created exactly. However, some filesystems (FAT, various network
// filesystems, Android's storage layer) store timestamps with a granularity
// of one or two seconds, may round rather than truncate, or apply a timestamp
// change asynchronously. In those cases the time observed later can differ
// from both the recorded on-disk time and the virtual time by up to the
// filesystem's timestamp granularity. Since a mapping is only stored when the
// filesystem could not represent the virtual time exactly, treat an on-disk
// time within the coarsest granularity we support as a match rather than
// reporting a spurious modification.
func (f *mtimeFS) virtualMtime(name string, onDisk time.Time) (time.Time, bool) {
	ondisk, virtual := f.load(name)
	if virtual.IsZero() {
		return time.Time{}, false
	}
	if ondisk.Equal(onDisk) {
		return virtual, true
	}
	if absDuration(onDisk.Sub(virtual)) <= maxMtimeGranularity {
		return virtual, true
	}
	return time.Time{}, false
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// The mtimeFileInfo is an os.FileInfo that lies about the ModTime().

type mtimeFileInfo struct {
	FileInfo

	mtime time.Time
}

func (m mtimeFileInfo) ModTime() time.Time {
	return m.mtime
}

type mtimeFile struct {
	File

	fs *mtimeFS
}

func (f mtimeFile) Stat() (FileInfo, error) {
	info, err := f.File.Stat()
	if err != nil {
		return nil, err
	}

	if virtual, ok := f.fs.virtualMtime(f.Name(), info.ModTime()); ok {
		info = mtimeFileInfo{
			FileInfo: info,
			mtime:    virtual,
		}
	}

	return info, nil
}

// Used by copyRange to unwrap to the real file and access SyscallConn
func (f mtimeFile) unwrap() File {
	return f.File
}

func GetMtimeMapping(fs Filesystem, file string) (ondisk, virtual time.Time) {
	fs, ok := unwrapFilesystem[*mtimeFS](fs)
	if !ok {
		return time.Time{}, time.Time{}
	}
	mtimeFs, ok := fs.(*mtimeFS)
	if !ok {
		return time.Time{}, time.Time{}
	}
	return mtimeFs.load(file)
}
