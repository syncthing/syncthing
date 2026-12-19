// Copyright (C) 2018 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package model

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/d4l3k/messagediff"

	"github.com/syncthing/syncthing/internal/db/sqlite"
	"github.com/syncthing/syncthing/lib/build"
	"github.com/syncthing/syncthing/lib/config"
	"github.com/syncthing/syncthing/lib/events"
	"github.com/syncthing/syncthing/lib/fs"
	"github.com/syncthing/syncthing/lib/ignore"
	"github.com/syncthing/syncthing/lib/protocol"
	"github.com/syncthing/syncthing/lib/rand"
)

type unifySubsCase struct {
	in     []string // input to unifySubs
	exists []string // paths that exist in the database
	out    []string // expected output
}

func unifySubsCases() []unifySubsCase {
	cases := []unifySubsCase{
		{
			// 0. trailing slashes are cleaned, known paths are just passed on
			[]string{"foo/", "bar//"},
			[]string{"foo", "bar"},
			[]string{"bar", "foo"}, // the output is sorted
		},
		{
			// 1. "foo/bar" gets trimmed as it's covered by foo
			[]string{"foo", "bar/", "foo/bar/"},
			[]string{"foo", "bar"},
			[]string{"bar", "foo"},
		},
		{
			// 2. "" gets simplified to the empty list; ie scan all
			[]string{"foo", ""},
			[]string{"foo"},
			nil,
		},
		{
			// 3. "foo/bar" is unknown, but it's kept
			// because its parent is known
			[]string{"foo/bar"},
			[]string{"foo"},
			[]string{"foo/bar"},
		},
		{
			// 4. two independent known paths, both are kept
			// "usr/lib" is not a prefix of "usr/libexec"
			[]string{"usr/lib", "usr/libexec"},
			[]string{"usr", "usr/lib", "usr/libexec"},
			[]string{"usr/lib", "usr/libexec"},
		},
		{
			// 5. "usr/lib" is a prefix of "usr/lib/exec"
			[]string{"usr/lib", "usr/lib/exec"},
			[]string{"usr", "usr/lib", "usr/libexec"},
			[]string{"usr/lib"},
		},
		{
			// 6. .stignore and .stfolder are special and are passed on
			// verbatim even though they are unknown
			[]string{config.DefaultMarkerName, ".stignore"},
			[]string{},
			[]string{config.DefaultMarkerName, ".stignore"},
		},
		{
			// 7. but the presence of something else unknown forces an actual
			// scan
			[]string{config.DefaultMarkerName, ".stignore", "foo/bar"},
			[]string{},
			[]string{config.DefaultMarkerName, ".stignore", "foo"},
		},
		{
			// 8. explicit request to scan all
			nil,
			[]string{"foo"},
			nil,
		},
		{
			// 9. empty list of subs
			[]string{},
			[]string{"foo"},
			nil,
		},
		{
			// 10. absolute path
			[]string{"/foo"},
			[]string{"foo"},
			[]string{"foo"},
		},
	}

	if build.IsWindows {
		// Fixup path separators
		for i := range cases {
			for j, p := range cases[i].in {
				cases[i].in[j] = filepath.FromSlash(p)
			}
			for j, p := range cases[i].exists {
				cases[i].exists[j] = filepath.FromSlash(p)
			}
			for j, p := range cases[i].out {
				cases[i].out[j] = filepath.FromSlash(p)
			}
		}
	}

	return cases
}

func TestUnifySubs(t *testing.T) {
	cases := unifySubsCases()
	for i, tc := range cases {
		exists := func(f string) bool {
			return slices.Contains(tc.exists, f)
		}
		out := unifySubs(tc.in, exists)
		if diff, equal := messagediff.PrettyDiff(tc.out, out); !equal {
			t.Errorf("Case %d failed; got %v, expected %v, diff:\n%s", i, out, tc.out, diff)
		}
	}
}

func BenchmarkUnifySubs(b *testing.B) {
	cases := unifySubsCases()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, tc := range cases {
			exists := func(f string) bool {
				return slices.Contains(tc.exists, f)
			}
			unifySubs(tc.in, exists)
		}
	}
}

type mtimeCountingDB struct {
	*sqlite.DB
	lookups int
}

func (db *mtimeCountingDB) GetMtime(folder, name string) (time.Time, time.Time) {
	db.lookups++
	return db.DB.GetMtime(folder, name)
}

func setupDeletionCheck(t testing.TB, cfg config.FolderConfiguration) (*folder, *mtimeCountingDB) {
	t.Helper()
	sdb, err := sqlite.Open(t.TempDir())
	must(t, err)
	t.Cleanup(func() { must(t, sdb.Close()) })

	db := &mtimeCountingDB{DB: sdb}
	f := newFolder(&model{sdb: db}, ignore.New(cfg.Filesystem()), cfg, events.NoopLogger, nil, nil)
	return f, db
}

func TestDeletionCheckMtime(t *testing.T) {
	cfg := newFolderConfig()
	cfg.Path = rand.String(32) + "?insens=true&timeprecisionsecond=true"
	f, db := setupDeletionCheck(t, cfg)

	// Use a file in a subdirectory so we also stat the parent.
	file := genFiles(1)[0]
	file.Name = filepath.Join("dir", "file")
	file.Size = int64(file.Blocks[0].Size)
	must(t, f.mtimefs.Mkdir("dir", 0o755))
	writeFile(t, f.mtimefs, file.Name, make([]byte, file.Size))
	must(t, db.Update(f.ID, protocol.LocalDeviceID, []protocol.FileInfo{file}))

	// The filesystem only supports whole seconds. We should still get the
	// full precision when looking at the file through the mtime filesystem.
	mtime := time.Unix(1234567890, 123)
	must(t, f.mtimefs.Chtimes(file.Name, mtime, mtime))
	info, err := f.mtimefs.Lstat(file.Name)
	must(t, err)
	if !info.ModTime().Equal(mtime) {
		t.Fatalf("Got mtime %v, expected %v", info.ModTime(), mtime)
	}

	// A new file with the same contents is a rename candidate only
	// when the old name has disappeared.
	other := file
	other.Name = "other"
	other.BlocksHash = protocol.BlocksHash(other.Blocks)

	check := func(wantChanges int, wantRename bool) {
		t.Helper()
		db.lookups = 0
		changes, err := f.scanSubdirsDeletedAndIgnored(t.Context(), []string{""}, f.newScanBatch())
		must(t, err)
		if changes != wantChanges {
			t.Errorf("Got %d changes, expected %d", changes, wantChanges)
		}
		if _, found := f.findRename(t.Context(), other, f.newScanBatch()); found != wantRename {
			t.Errorf("Got rename = %v, expected %v", found, wantRename)
		}
		if db.lookups != 0 {
			t.Errorf("Got %d unnecessary mtime lookups", db.lookups)
		}
	}

	check(0, false)

	// A case-only rename through the mtime filesystem should be visible
	// to the deletion check even though the underlying fs is insensitive.
	must(t, f.mtimefs.Rename(file.Name, filepath.Join("dir", "FILE")))
	check(1, true)
}

func BenchmarkScanDeletedAndIgnored(b *testing.B) {
	// Check for deletions in a folder with 10k unchanged files.
	cfg := newFolderConfig()
	cfg.FilesystemType = config.FilesystemTypeBasic
	cfg.Path = b.TempDir()
	f, db := setupDeletionCheck(b, cfg)
	files := genFiles(10_000)
	for _, file := range files {
		writeFile(b, f.fs, file.Name, nil)
	}
	must(b, db.Update(f.ID, protocol.LocalDeviceID, files))

	for _, tc := range []struct {
		name string
		fs   fs.Filesystem
	}{
		{"mtime=on", f.mtimefs},
		{"mtime=off", f.fs},
	} {
		b.Run(tc.name, func(b *testing.B) {
			f.fs = tc.fs
			scan := func() {
				changes, err := f.scanSubdirsDeletedAndIgnored(b.Context(), []string{""}, f.newScanBatch())
				if err != nil || changes != 0 {
					b.Fatalf("got %d changes, %v", changes, err)
				}
			}

			// Warm up the case cache and database before timing.
			scan()
			db.lookups = 0
			b.ReportAllocs()
			for b.Loop() {
				scan()
			}
			b.ReportMetric(float64(db.lookups)/float64(b.N), "GetMtime/op")
			b.ReportMetric(float64(len(files))*float64(b.N)/b.Elapsed().Seconds(), "files/s")
		})
	}
}

func TestSetPlatformData(t *testing.T) {
	// Checks that setPlatformData runs without error when applied to a temp
	// file, named differently than the given FileInfo.

	fs := fs.NewFilesystem(fs.FilesystemTypeFake, rand.String(32))
	if fd, err := fs.Create("file.tmp"); err != nil {
		t.Fatal(err)
	} else {
		fd.Close()
	}

	xattr := []protocol.Xattr{{Name: "user.foo", Value: []byte("bar")}}
	fi := &protocol.FileInfo{
		Name:        "should be ignored",
		Permissions: 0o400,
		ModifiedS:   1234567890,
		Platform: protocol.PlatformData{
			Linux:   &protocol.XattrData{Xattrs: xattr},
			Darwin:  &protocol.XattrData{Xattrs: xattr},
			FreeBSD: &protocol.XattrData{Xattrs: xattr},
			NetBSD:  &protocol.XattrData{Xattrs: xattr},
		},
	}

	// Minimum required to support setPlatformData
	sr := &sendReceiveFolder{
		folder: &folder{
			FolderConfiguration: config.FolderConfiguration{
				SyncXattrs: true,
			},
			mtimefs: fs,
		},
	}

	if err := sr.setPlatformData(fi, "file.tmp"); err != nil {
		t.Error(err)
	}
}
