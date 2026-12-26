// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package fs

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMountCasefold(t *testing.T) {
	formats := []string{"NTFS", "exFAT", "FAT32", "ReFS"}
	testCasefoldImages(t, formats, testWindowsCasefold)
}

func testWindowsCasefold(t *testing.T, format string) {
	// Mounting a VHDX requires an elevated shell.
	shell, err := exec.LookPath("powershell.exe")
	if err != nil {
		shell, err = exec.LookPath("pwsh.exe")
		if err != nil {
			t.Skip("PowerShell not installed")
		}
	}

	// The runner's temp directory can contain an 8.3 name (RUNNER~1).
	// Use the long path when comparing against the mounted image.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "fold.vhdx")
	run := func(script string, args ...string) (string, error) {
		args = append([]string{"-NoProfile", "-NonInteractive", "-File", filepath.Join("testscripts", script), "-Path", image}, args...)
		out, err := exec.Command(shell, args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	// Register cleanup before creating the image, in case setup
	// fails after the image is mounted.
	t.Cleanup(func() {
		if out, err := run("remove-vhdx.ps1"); err != nil {
			t.Errorf("removing %q: %v: %s", image, err, out)
		}
	})
	drive, err := run("create-vhdx.ps1", "-FileSystem", format)
	if err != nil {
		if strings.Contains(drive, "not supported") {
			// ReFS is not supported on Windows 11 Pro, etc.
			lines := strings.Split(strings.ReplaceAll(drive, "\r\n", "\n"), "\n")
			t.Skipf("skipping test: cannot create %s image: %v", format, lines[0])
		}
		t.Logf("err.Error()=%v, err=%T", err.Error(), err)
		t.Fatalf("creating %s image: %v: %s", format, err, drive)
	}
	if len(drive) != 1 || drive[0] < 'A' || drive[0] > 'Z' {
		t.Fatalf("unexpected drive letter %q", drive)
	}
	testCasefold(t, drive+":\\", false)
}
