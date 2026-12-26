# Copyright (C) 2026 The Syncthing Authors.
#
# This Source Code Form is subject to the terms of the Mozilla Public
# License, v. 2.0. If a copy of the MPL was not distributed with this file,
# You can obtain one at https://mozilla.org/MPL/2.0/.

param (
    [Parameter(Mandatory)]
    [ValidatePattern('\.vhdx$')]
    [string]$Path,

    [ValidateSet("exFAT", "FAT", "FAT32", "NTFS", "ReFS")]
    [string]$FileSystem = 'NTFS'
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'

# The Hyper-V module isn't available on all Windows runners.
if (Get-Command New-VHD -ErrorAction SilentlyContinue) {
    New-VHD -Path $Path -Dynamic -SizeBytes 2GB | Out-Null
}
else {
    $create = 'create vdisk file="{0}" type=expandable maximum=2048' -f $Path
    $out = $create | diskpart.exe
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $Path)) {
        throw "Creating $Path failed: $out"
    }
}

# Mount-DiskImage -PassThru can return the image's state before attachment.
# Query the image again until Windows has assigned it a disk.
Mount-DiskImage -ImagePath $Path -NoDriveLetter | Out-Null
$disks = @()
for ($i = 0; $i -lt 20; $i++) {
    $vhd = Get-DiskImage -ImagePath $Path
    if ($vhd.Attached -and $null -ne $vhd.Number -and $vhd.DevicePath) {
        $disks = @($vhd | Get-Disk)
        if ($disks.Count -gt 0) { break }
    }
    Start-Sleep -Milliseconds 250
}
if ($disks.Count -ne 1) {
    throw "Expected one disk for $Path, got $($disks.Count) (attached=$($vhd.Attached), number=$($vhd.Number), device=$($vhd.DevicePath))"
}

# Verify that the disk maps back to our image before initializing it.
$disk = $disks[0]
if ($disk.IsBoot -or $disk.IsSystem -or $disk.PartitionStyle -ne 'RAW') {
    throw "Refusing to initialize disk $($disk.Number) for $Path (boot=$($disk.IsBoot), system=$($disk.IsSystem), style=$($disk.PartitionStyle))"
}
$image = Get-DiskImage -DevicePath $vhd.DevicePath
if ($disk.Number -ne $vhd.Number -or $image.Number -ne $disk.Number -or $image.ImagePath -ne $Path) {
    throw "Expected disk $($vhd.Number) for $Path, got disk $($disk.Number) backed by $($image.ImagePath) (number=$($image.Number))"
}

$partitionStyle = if ($FileSystem -in @("exFAT", "NTFS", "ReFS")) { "GPT" } else { "MBR" }
$part = $disk | Initialize-Disk -PartitionStyle $partitionStyle -PassThru |
    New-Partition -UseMaximumSize -AssignDriveLetter
if ($part.DiskNumber -ne $vhd.Number) {
    throw "Unexpected partition for $Path"
}

Format-Volume -Partition $part -FileSystem $FileSystem -Confirm:$false | Out-Null
$vol = Get-Volume -DriveLetter $part.DriveLetter
if ($vol.FileSystem -ne $FileSystem) {
    throw "Requested $FileSystem but got $($vol.FileSystem) on $($part.DriveLetter):"
}

$part.DriveLetter
