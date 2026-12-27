//go:build !windows

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func rejectSymlinkDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat config directory %s: %w", dir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("config directory %s must not be a symbolic link", dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("config directory %s is not a directory", dir)
	}
	return nil
}

func openCredentialFileNoFollow(path string) (*os.File, error) {
	if err := rejectSymlinkDir(filepath.Dir(path)); err != nil {
		return nil, err
	}

	// Open with O_NOFOLLOW|O_NONBLOCK so symlinks fail with ELOOP and FIFOs/devices never stall.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, os.ErrNotExist
		}
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("credentials file %s must not be a symbolic link", path)
		}
		return nil, fmt.Errorf("open credentials file %s: %w", path, err)
	}

	f := os.NewFile(uintptr(fd), path)
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat credentials file %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("credentials file %s must be a regular file", path)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("credentials file %s has unsafe permissions %04o (must be owner-only, e.g. 0600)", path, perm)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		_ = f.Close()
		return nil, fmt.Errorf("credentials file %s must be owned by current user", path)
	}
	if fi.Size() > maxCredentialsFileBytes {
		_ = f.Close()
		return nil, fmt.Errorf("credentials file %s exceeds maximum size of %d bytes", path, maxCredentialsFileBytes)
	}
	return f, nil
}
