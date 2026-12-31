// Copyright (C) 2016 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syncthing/syncthing/lib/build"
)

func TestMtimeFS(t *testing.T) {
	td := t.TempDir()
	os.Mkdir(filepath.Join(td, "testdata"), 0o755)
	os.WriteFile(filepath.Join(td, "testdata", "exists0"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(td, "testdata", "exists1"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(td, "testdata", "exists2"), []byte("hello"), 0o644)

	// a random time with nanosecond precision
	testTime := time.Unix(1234567890, 123456789)

	mtimefs := newMtimeFS(td, make(mapStore))

	// Do one Chtimes call that will go through to the normal filesystem
	mtimefs.chtimes = os.Chtimes
	if err := mtimefs.Chtimes("testdata/exists0", testTime, testTime); err != nil {
		t.Error("Should not have failed:", err)
	}

	// Do one call that gets an error back from the underlying Chtimes
	mtimefs.chtimes = failChtimes
	if err := mtimefs.Chtimes("testdata/exists1", testTime, testTime); err != nil {
		t.Error("Should not have failed:", err)
	}

	// Do one call that gets struck by an exceptionally evil Chtimes
	mtimefs.chtimes = evilChtimes
	if err := mtimefs.Chtimes("testdata/exists2", testTime, testTime); err != nil {
		t.Error("Should not have failed:", err)
	}

	// All of the calls were successful, so an Lstat on them should return
	// the test timestamp.

	for _, file := range []string{"testdata/exists0", "testdata/exists1", "testdata/exists2"} {
		if info, err := mtimefs.Lstat(file); err != nil {
			t.Error("Lstat shouldn't fail:", err)
		} else if !info.ModTime().Equal(testTime) {
			t.Errorf("Time mismatch; %v != expected %v", info.ModTime(), testTime)
		}
	}

	// The two last files should certainly not have the correct timestamp
	// when looking directly on disk though.

	for _, file := range []string{"testdata/exists1", "testdata/exists2"} {
		if info, err := os.Lstat(filepath.Join(td, file)); err != nil {
			t.Error("Lstat shouldn't fail:", err)
		} else if info.ModTime().Equal(testTime) {
			t.Errorf("Unexpected time match; %v == %v", info.ModTime(), testTime)
		}
	}

	// Changing the timestamp on disk should be reflected in a new Lstat
	// call. Choose a time that is likely to be able to be on all reasonable
	// filesystems.

	testTime = time.Now().Add(5 * time.Hour).Truncate(time.Minute)
	os.Chtimes(filepath.Join(td, "testdata/exists0"), testTime, testTime)
	if info, err := mtimefs.Lstat("testdata/exists0"); err != nil {
		t.Error("Lstat shouldn't fail:", err)
	} else if !info.ModTime().Equal(testTime) {
		t.Errorf("Time mismatch; %v != expected %v", info.ModTime(), testTime)
	}
}

func TestMtimeFSWalk(t *testing.T) {
	dir := t.TempDir()

	mtimefs, walkFs := newMtimeFSWithWalk(dir, make(mapStore))
	underlying := mtimefs.Filesystem
	mtimefs.chtimes = failChtimes

	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldStat, err := mtimefs.Lstat("file")
	if err != nil {
		t.Fatal(err)
	}

	newTime := time.Now().Add(-2 * time.Hour)

	if err := mtimefs.Chtimes("file", newTime, newTime); err != nil {
		t.Fatal(err)
	}

	if newStat, err := mtimefs.Lstat("file"); err != nil {
		t.Fatal(err)
	} else if !newStat.ModTime().Equal(newTime) {
		t.Errorf("expected time %v, lstat time %v", newTime, newStat.ModTime())
	}

	if underlyingStat, err := underlying.Lstat("file"); err != nil {
		t.Fatal(err)
	} else if !underlyingStat.ModTime().Equal(oldStat.ModTime()) {
		t.Errorf("expected time %v, lstat time %v", oldStat.ModTime(), underlyingStat.ModTime())
	}

	found := false
	_ = walkFs.Walk("", func(path string, info FileInfo, err error) error {
		if path == "file" {
			found = true
			if !info.ModTime().Equal(newTime) {
				t.Errorf("expected time %v, lstat time %v", newTime, info.ModTime())
			}
		}
		return nil
	})

	if !found {
		t.Error("did not find")
	}
}

func TestMtimeFSOpen(t *testing.T) {
	dir := t.TempDir()

	mtimefs := newMtimeFS(dir, make(mapStore))
	underlying := mtimefs.Filesystem
	mtimefs.chtimes = failChtimes

	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldStat, err := mtimefs.Lstat("file")
	if err != nil {
		t.Fatal(err)
	}

	newTime := time.Now().Add(-2 * time.Hour)

	if err := mtimefs.Chtimes("file", newTime, newTime); err != nil {
		t.Fatal(err)
	}

	if newStat, err := mtimefs.Lstat("file"); err != nil {
		t.Fatal(err)
	} else if !newStat.ModTime().Equal(newTime) {
		t.Errorf("expected time %v, lstat time %v", newTime, newStat.ModTime())
	}

	if underlyingStat, err := underlying.Lstat("file"); err != nil {
		t.Fatal(err)
	} else if !underlyingStat.ModTime().Equal(oldStat.ModTime()) {
		t.Errorf("expected time %v, lstat time %v", oldStat.ModTime(), underlyingStat.ModTime())
	}

	fd, err := mtimefs.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()

	info, err := fd.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(newTime) {
		t.Errorf("expected time %v, lstat time %v", newTime, info.ModTime())
	}
}

func TestMtimeFSInsensitive(t *testing.T) {
	if build.IsDarwin || build.IsWindows {
		// blatantly assume file systems here are case insensitive. Might be
		// a spurious failure on oddly configured systems.
	} else {
		t.Skip("need case insensitive FS")
	}

	theTest := func(t *testing.T, fs *mtimeFS, shouldSucceed bool) {
		fs.RemoveAll("testdata")
		defer fs.RemoveAll("testdata")
		fs.Mkdir("testdata", 0o755)
		WriteFile(fs, "testdata/FiLe", []byte("hello"), 0o644)

		// a random time with nanosecond precision
		testTime := time.Unix(1234567890, 123456789)

		// Do one call that gets struck by an exceptionally evil Chtimes, with a
		// different case from what is on disk.
		fs.chtimes = evilChtimes
		if err := fs.Chtimes("testdata/fIlE", testTime, testTime); err != nil {
			t.Error("Should not have failed:", err)
		}

		// Check that we get back the mtime we set, if we were supposed to succeed.
		info, err := fs.Lstat("testdata/FILE")
		if err != nil {
			t.Error("Lstat shouldn't fail:", err)
		} else if info.ModTime().Equal(testTime) != shouldSucceed {
			t.Errorf("Time mismatch; got %v, comparison %v, expected equal=%v", info.ModTime(), testTime, shouldSucceed)
		}
	}

	// The test should fail with a case sensitive mtimefs
	t.Run("with case sensitive mtimefs", func(t *testing.T) {
		theTest(t, newMtimeFS(t.TempDir(), make(mapStore)), false)
	})

	// And succeed with a case insensitive one.
	t.Run("with case insensitive mtimefs", func(t *testing.T) {
		theTest(t, newMtimeFS(t.TempDir(), make(mapStore), WithCaseInsensitivity(true)), true)
	})
}

func TestMtimeFSCoarseTimestamps(t *testing.T) {
	// The virtual time has nanosecond precision that a coarse filesystem
	// cannot represent. Use an odd second so that the one- and two-second
	// truncations differ.
	virtual := time.Unix(1234567891, 987654321)

	testCases := []struct {
		name    string
		applied time.Time
		want    time.Time
	}{
		// Timestamps truncated to the filesystem's granularity.
		{"truncated to second", virtual.Truncate(time.Second), virtual},
		{"truncated to two seconds", virtual.Truncate(2 * time.Second), virtual},
		// Timestamps rounded up rather than truncated.
		{"rounded up to second", virtual.Truncate(time.Second).Add(time.Second), virtual},
		{"rounded up to two seconds", virtual.Truncate(2 * time.Second).Add(2 * time.Second), virtual},
		// A genuine change outside the supported granularity.
		{"changed", virtual.Add(maxMtimeGranularity + time.Second), virtual.Add(maxMtimeGranularity + time.Second)},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			td := t.TempDir()
			file := "file"
			if err := os.WriteFile(filepath.Join(td, file), []byte("hello"), 0o644); err != nil {
				t.Fatal(err)
			}

			mtimefs := newMtimeFS(td, make(mapStore))

			// Simulate a filesystem that applies timestamp changes
			// asynchronously: the Chtimes call itself doesn't change anything
			// on disk, so the mapping is recorded against the old on-disk
			// time.
			mtimefs.chtimes = func(string, time.Time, time.Time) error { return nil }
			if err := mtimefs.Chtimes(file, virtual, virtual); err != nil {
				t.Fatal(err)
			}

			// Now the filesystem gets around to applying the timestamp, with
			// reduced precision.
			if err := os.Chtimes(filepath.Join(td, file), virtual, tc.applied); err != nil {
				t.Fatal(err)
			}

			info, err := mtimefs.Lstat(file)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(tc.want) {
				t.Errorf("expected %v, got %v", tc.want, info.ModTime())
			}
		})
	}
}

func TestMtimeFSRenameRemove(t *testing.T) {
	td := t.TempDir()
	file := "file"
	renamed := "renamed"

	virtual := time.Unix(1234567890, 987654321)
	ondisk := virtual.Truncate(time.Second)

	mtimefs := newMtimeFS(td, make(mapStore))
	// Pretend the underlying filesystem only stores whole seconds.
	mtimefs.chtimes = func(name string, atime, mtime time.Time) error {
		return os.Chtimes(name, atime, mtime.Truncate(time.Second))
	}

	if err := os.WriteFile(filepath.Join(td, file), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mtimefs.Chtimes(file, virtual, virtual); err != nil {
		t.Fatal(err)
	}

	// The mapping follows a rename, as a rename doesn't change the mtime.
	if err := mtimefs.Rename(file, renamed); err != nil {
		t.Fatal(err)
	}
	if info, err := mtimefs.Lstat(renamed); err != nil {
		t.Fatal(err)
	} else if !info.ModTime().Equal(virtual) {
		t.Errorf("expected %v after rename, got %v", virtual, info.ModTime())
	}
	if _, virtual := mtimefs.load(file); !virtual.IsZero() {
		t.Errorf("expected no mapping for old name, got %v", virtual)
	}

	// Removing the file removes the mapping, so a new file with the same
	// name and the same on-disk timestamp doesn't inherit the old virtual
	// timestamp.
	if err := mtimefs.Remove(renamed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(td, renamed), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(td, renamed), ondisk, ondisk); err != nil {
		t.Fatal(err)
	}
	if info, err := mtimefs.Lstat(renamed); err != nil {
		t.Fatal(err)
	} else if !info.ModTime().Equal(ondisk) {
		t.Errorf("expected %v, got stale virtual time %v", ondisk, info.ModTime())
	}
}

// The mapStore is a simple database

type mapStore map[string][2]time.Time

func (s mapStore) PutMtime(_, name string, real, virtual time.Time) error {
	s[name] = [2]time.Time{real, virtual}
	return nil
}

func (s mapStore) GetMtime(_, name string) (real, virtual time.Time) {
	v := s[name]
	return v[0], v[1]
}

func (s mapStore) DeleteMtime(_, name string) error {
	delete(s, name)
	return nil
}

// failChtimes does nothing, and fails
func failChtimes(_ string, _, _ time.Time) error {
	return errors.New("no")
}

// evilChtimes will set an mtime that's 300 days in the future of what was
// asked for, and truncate the time to the closest hour.
func evilChtimes(name string, mtime, atime time.Time) error {
	return os.Chtimes(name, mtime.Add(300*time.Hour).Truncate(time.Hour), atime.Add(300*time.Hour).Truncate(time.Hour))
}

func newMtimeFS(path string, db database, options ...MtimeFSOption) *mtimeFS {
	mtimefs, _ := newMtimeFSWithWalk(path, db, options...)
	return mtimefs
}

func newMtimeFSWithWalk(path string, db database, options ...MtimeFSOption) (*mtimeFS, *walkFilesystem) {
	fs := NewFilesystem(FilesystemTypeBasic, path, NewMtimeOption(db, "", options...))
	wfs, _ := unwrapFilesystem[*walkFilesystem](fs)
	mfs, _ := unwrapFilesystem[*mtimeFS](fs)
	return mfs, wfs
}
