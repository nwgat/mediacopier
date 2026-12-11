//go:build windows

package main

import (
	"encoding/binary"
	"strings"
	"syscall"
	"unsafe"
)

const (
	driveRemovable = 2
	driveFixed     = 3

	ioctlStorageQueryProperty = 0x002D1400

	busTypeUSB = 7
	busTypeSD  = 12
	busTypeMMC = 13
)

var (
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	procGetLogicalDriveStringsW = kernel32.NewProc("GetLogicalDriveStringsW")
	procGetDriveTypeW           = kernel32.NewProc("GetDriveTypeW")
	procGetVolumeInformationW   = kernel32.NewProc("GetVolumeInformationW")
)

// storagePropertyQuery matches Win32 STORAGE_PROPERTY_QUERY.
type storagePropertyQuery struct {
	PropertyID           uint32
	QueryType            uint32
	AdditionalParameters [1]byte
}

func getRemovableDrives() map[string]bool {
	drives := make(map[string]bool)

	for _, root := range getLogicalDriveRoots() {
		rootPtr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}

		driveType, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
		switch driveType {
		case driveRemovable:
			// Removable media (USB flash drives, SD cards, etc.)
		case driveFixed:
			// External USB HDDs/SSDs often report DRIVE_FIXED on Windows.
			if !isUSBStorageDrive(root) {
				continue
			}
		default:
			continue
		}

		// Ensure media is actually inserted and mounted (skips empty card readers).
		if !isVolumeReady(rootPtr) {
			continue
		}

		drives[root] = true
	}

	return drives
}

// getLogicalDriveRoots returns all logical drive root paths (e.g. "C:\", "E:\").
func getLogicalDriveRoots() []string {
	buf := make([]uint16, 256)
	n, _, _ := procGetLogicalDriveStringsW.Call(
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if n == 0 {
		return nil
	}
	if int(n) > len(buf) {
		buf = make([]uint16, n+1)
		n, _, _ = procGetLogicalDriveStringsW.Call(
			uintptr(len(buf)),
			uintptr(unsafe.Pointer(&buf[0])),
		)
		if n == 0 || int(n) > len(buf) {
			return nil
		}
	}

	var roots []string
	start := 0
	for i := 0; i < int(n); i++ {
		if buf[i] == 0 {
			if i > start {
				root := syscall.UTF16ToString(buf[start:i])
				if root != "" {
					if !strings.HasSuffix(root, `\`) {
						root += `\`
					}
					roots = append(roots, root)
				}
			}
			start = i + 1
		}
	}
	return roots
}

// isVolumeReady checks whether a drive root has mounted media with a readable filesystem.
func isVolumeReady(rootPtr *uint16) bool {
	var fsNameBuf [256]uint16
	ret, _, _ := procGetVolumeInformationW.Call(
		uintptr(unsafe.Pointer(rootPtr)),
		0,
		0,
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&fsNameBuf[0])),
		uintptr(len(fsNameBuf)),
	)
	return ret != 0
}

// isUSBStorageDrive queries STORAGE_DEVICE_DESCRIPTOR to check if a DRIVE_FIXED
// volume is connected over USB, SD, or MMC, or reports removable media.
func isUSBStorageDrive(root string) bool {
	driveLetter := strings.TrimSuffix(root, `\`)
	if len(driveLetter) < 2 {
		return false
	}
	devicePath, err := syscall.UTF16PtrFromString(`\\.\` + driveLetter)
	if err != nil {
		return false
	}

	handle, err := syscall.CreateFile(
		devicePath,
		0, // query-only access; does not require administrator privileges
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil,
		syscall.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)

	query := storagePropertyQuery{
		PropertyID: 0, // StorageDeviceProperty
		QueryType:  0, // PropertyStandardQuery
	}
	var outBuf [1024]byte
	var bytesReturned uint32

	err = syscall.DeviceIoControl(
		handle,
		ioctlStorageQueryProperty,
		(*byte)(unsafe.Pointer(&query)),
		uint32(unsafe.Sizeof(query)),
		&outBuf[0],
		uint32(len(outBuf)),
		&bytesReturned,
		nil,
	)
	if err != nil || bytesReturned < 32 {
		return false
	}

	// STORAGE_DEVICE_DESCRIPTOR offsets:
	// offset 10: RemovableMedia (BOOLEAN)
	// offset 28: BusType (STORAGE_BUS_TYPE / uint32)
	removableMedia := outBuf[10] != 0
	busType := binary.LittleEndian.Uint32(outBuf[28:32])

	return removableMedia || busType == busTypeUSB || busType == busTypeSD || busType == busTypeMMC
}
