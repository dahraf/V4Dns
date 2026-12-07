package main

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockMutation() (*os.File, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("changing DNS requires root; rerun with sudo")
	}
	return lockFile("/run/v4dns.lock")
}

// Close releases the kernel lock. Keep the inode in place so a second
// process cannot acquire a different lock while the first one is active.
func lockFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, fmt.Errorf("open DNS transaction lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another V4Dns apply or rollback is running")
		}
		return nil, fmt.Errorf("lock DNS transaction: %w", err)
	}
	return file, nil
}
