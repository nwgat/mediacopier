//go:build !windows

package main

import (
	"strings"

	"github.com/shirou/gopsutil/v3/disk"
)

func getRemovableDrives() map[string]bool {
	drives := make(map[string]bool)
	partitions, err := disk.Partitions(false)
	if err != nil {
		return drives
	}

	for _, p := range partitions {
		optsString := strings.Join(p.Opts, ",")
		if strings.Contains(optsString, "removable") || strings.Contains(optsString, "external") {
			drives[p.Mountpoint] = true
			continue
		}
		if strings.HasPrefix(p.Mountpoint, "/media") ||
			strings.HasPrefix(p.Mountpoint, "/run/media") ||
			strings.HasPrefix(p.Mountpoint, "/Volumes/") {
			drives[p.Mountpoint] = true
		}
	}
	return drives
}
