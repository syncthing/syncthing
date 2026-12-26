// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build darwin && !ios

package fs

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMountCasefold(t *testing.T) {
	formats := []string{"APFS", "Case-sensitive APFS", "HFS+", "HFSX", "JHFS+", "JHFS+X", "UDF", "ExFAT", "MS-DOS FAT32"}
	testCasefoldImages(t, formats, testDarwinCasefold)
}

func testDarwinCasefold(t *testing.T, format string) {
	image := filepath.Join(t.TempDir(), "fold.sparseimage")
	out, err := exec.Command("hdiutil", "create", "-size", "512m", "-type", "SPARSE", "-fs", format, "-volname", "FOLD", image).CombinedOutput()
	if err != nil {
		if format == "APFS" {
			t.Fatalf("hdiutil create: %v: %s", err, out)
		}
		// The available formats vary between macOS versions.
		t.Skipf("hdiutil create: %v: %s", err, out)
	}

	mount := casefoldMountPoint(t)
	before, err := os.Stat(mount)
	if err != nil {
		t.Fatal(err)
	}
	out, err = exec.Command("hdiutil", "attach", "-nobrowse", "-mountpoint", mount, image).CombinedOutput()
	if err != nil {
		t.Fatalf("hdiutil attach: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("hdiutil", "detach", mount).CombinedOutput(); err != nil {
			t.Errorf("hdiutil detach %q: %v: %s", mount, err, out)
		}
	})
	after, err := os.Stat(mount)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Fatalf("image not mounted at %q", mount)
	}
	testCasefold(t, mount, false)
}
