//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

func freeSpace(p string) (free, total uint64, ok bool) {
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0, 0, false
	}
	return uint64(s.Bavail) * uint64(s.Bsize), uint64(s.Blocks) * uint64(s.Bsize), true
}

func isDiskFull(err error) bool { return errors.Is(err, syscall.ENOSPC) }

func isTooBig(err error) bool { return errors.Is(err, syscall.EFBIG) }

func isInUse(err error) bool { return false }

func sameVolume(a, b string) bool {
	ia, e1 := os.Stat(a)
	ib, e2 := os.Stat(b)
	if e1 != nil || e2 != nil {
		return false
	}
	sa, ok1 := ia.Sys().(*syscall.Stat_t)
	sb, ok2 := ib.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && sa.Dev == sb.Dev
}

func openInSystem(target string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, target).Start()
}

func drives() []string { return nil }
