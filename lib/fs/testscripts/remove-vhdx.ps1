# Copyright (C) 2026 The Syncthing Authors.
#
# This Source Code Form is subject to the terms of the Mozilla Public
# License, v. 2.0. If a copy of the MPL was not distributed with this file,
# You can obtain one at https://mozilla.org/MPL/2.0/.

param (
    [Parameter(Mandatory)]
    [ValidatePattern('\.vhdx$')]
    [string]$Path
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# Cleanup also runs if creating or mounting the image failed.
if (Test-Path -LiteralPath $Path) {
    if ((Get-DiskImage -ImagePath $Path).Attached) {
        Dismount-DiskImage -ImagePath $Path
    }
    Remove-Item -LiteralPath $Path -Force
}
