package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	procFree     = kernel32.NewProc("GetDiskFreeSpaceExW")
	procDrives   = kernel32.NewProc("GetLogicalDrives")
	procDriveTyp = kernel32.NewProc("GetDriveTypeW")
)

func freeSpace(p string) (free, total uint64, ok bool) {
	u, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return 0, 0, false
	}
	r, _, _ := procFree.Call(uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)), 0)
	return free, total, r != 0
}

func isDiskFull(err error) bool {
	return errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39))
}

func isTooBig(err error) bool { return errors.Is(err, syscall.Errno(223)) }

func isInUse(err error) bool {
	return errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33))
}

func sameVolume(a, b string) bool {
	return strings.EqualFold(filepath.VolumeName(a), filepath.VolumeName(b))
}

func openInSystem(target string) error {
	if strings.HasPrefix(target, "http") {
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	}
	return exec.Command("explorer", target).Start()
}

func drives() []string {
	mask, _, _ := procDrives.Call()
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		d := string(rune('A'+i)) + `:\`
		u, _ := syscall.UTF16PtrFromString(d)
		t, _, _ := procDriveTyp.Call(uintptr(unsafe.Pointer(u)))
		if t == 2 || t == 3 || t == 4 { // removível, fixo, rede
			out = append(out, d)
		}
	}
	return out
}
