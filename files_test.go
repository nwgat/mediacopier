package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestCollectFilesOnDriveSkipsSystemAndUnreadableDirs(t *testing.T) {
	root := t.TempDir()

	// Normal media files
	mustWriteFile(t, filepath.Join(root, "DCIM", "100MEDIA", "IMG_0001.JPG"), "img1")
	mustWriteFile(t, filepath.Join(root, "DCIM", "100MEDIA", "VID_0002.MP4"), "vid2")
	mustWriteFile(t, filepath.Join(root, "readme.txt"), "hello")

	// OS system / trash folders that should be skipped
	mustWriteFile(t, filepath.Join(root, "System Volume Information", "IndexerVolumeGuid"), "guid")
	mustWriteFile(t, filepath.Join(root, "$RECYCLE.BIN", "deleted.jpg"), "del")
	mustWriteFile(t, filepath.Join(root, ".Trashes", "mac.jpg"), "mac")
	mustWriteFile(t, filepath.Join(root, ".Trash-1000", "linux.jpg"), "lin")

	// Unreadable directory (simulates permission denied on non-system folders)
	if runtime.GOOS != "windows" {
		restricted := filepath.Join(root, "restricted")
		if err := os.MkdirAll(restricted, 0o755); err != nil {
			t.Fatal(err)
		}
		mustWriteFile(t, filepath.Join(restricted, "secret.txt"), "secret")
		if err := os.Chmod(restricted, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(restricted, 0o755)
		})
	}

	got, err := collectFilesOnDrive(root)
	if err != nil {
		t.Fatalf("collectFilesOnDrive returned unexpected error: %v", err)
	}

	want := []string{
		filepath.Join("DCIM", "100MEDIA", "IMG_0001.JPG"),
		filepath.Join("DCIM", "100MEDIA", "VID_0002.MP4"),
		"readme.txt",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collectFilesOnDrive() = %v, want %v", got, want)
	}
}

func TestCollectFilesOnDriveMissingRootReturnsError(t *testing.T) {
	_, err := collectFilesOnDrive(filepath.Join(t.TempDir(), "does-not-exist"))
	if err == nil {
		t.Fatal("expected error for missing drive root, got nil")
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
