package main

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

func shouldSkipDir(name string) bool {
	switch strings.ToLower(name) {
	case "system volume information", "$recycle.bin", "recycler",
		".spotlight-v100", ".trashes", ".fseventsd", ".temporaryitems",
		"lost+found":
		return true
	}
	return strings.HasPrefix(name, ".Trash-")
}

func collectFilesOnDrive(drivePath string) ([]string, error) {
	var filePaths []string

	err := filepath.WalkDir(drivePath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == drivePath {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != drivePath && shouldSkipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(drivePath, path)
		if relErr != nil {
			return nil
		}
		filePaths = append(filePaths, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(filePaths)
	return filePaths, nil
}
