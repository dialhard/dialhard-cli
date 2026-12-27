//go:build windows

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

	lfi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("stat credentials file %s: %w", path, err)
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("credentials file %s must not be a symbolic link", path)
	}
	if !lfi.Mode().IsRegular() {
		return nil, fmt.Errorf("credentials file %s must be a regular file", path)
	}
	if lfi.Size() > maxCredentialsFileBytes {
		return nil, fmt.Errorf("credentials file %s exceeds maximum size of %d bytes", path, maxCredentialsFileBytes)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open credentials file %s: %w", path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat credentials file %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("credentials file %s must be a regular file", path)
	}
	if fi.Size() > maxCredentialsFileBytes {
		_ = f.Close()
		return nil, fmt.Errorf("credentials file %s exceeds maximum size of %d bytes", path, maxCredentialsFileBytes)
	}
	return f, nil
}
