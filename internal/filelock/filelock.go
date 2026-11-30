// Package filelock serializes pzmod processes that write the same
// servertest.ini. It takes an advisory, exclusive lock on a small lock file in
// pzmod's config folder (never on the config itself, which the game server must
// stay free to read and write). The operating system drops the lock when the
// process exits, so a crashed command never leaves it held.
package filelock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ErrBusy is returned when another process kept the lock for the whole wait.
var ErrBusy = errors.New("another pzmod command is changing this file")

// ErrUnavailable wraps a failure to take the lock at all (a folder pzmod can't
// write, a filesystem without locks). Callers go ahead without it: the
// config's merge-on-save still guards against lost changes.
var ErrUnavailable = errors.New("can't take pzmod's file lock")

func unavailable(err error) error { return fmt.Errorf("%w: %v", ErrUnavailable, err) }

// poll is how often a waiting Lock retries.
const poll = 25 * time.Millisecond

// ConfigLockPath is the lock file for the config at iniPath, under root
// (pzmod's config folder). Paths that name the same file share one lock.
func ConfigLockPath(root, iniPath string) string {
	p, err := filepath.Abs(iniPath)
	if err != nil {
		p = iniPath
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p = strings.ToLower(p) // usually case-insensitive filesystems
	}
	sum := sha256.Sum256([]byte(p))
	return filepath.Join(root, "locks", hex.EncodeToString(sum[:8])+".lock")
}

// Lock holds an exclusive lock on path (creating it and its folder as needed)
// until release is called, waiting up to wait for another holder to finish.
func Lock(ctx context.Context, path string, wait time.Duration) (release func(), err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, unavailable(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0666)
	if errors.Is(err, fs.ErrPermission) {
		// Created by another user (say root, in a container): a read-only
		// handle can hold the lock just as well.
		f, err = os.Open(path)
	}
	if err != nil {
		return nil, unavailable(err)
	}
	deadline := time.Now().Add(wait)
	for {
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, unavailable(err)
		}
		if ok {
			return func() { unlock(f); f.Close() }, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, ErrBusy
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// LockConfig is Lock on the config at iniPath's lock file under root.
func LockConfig(ctx context.Context, root, iniPath string, wait time.Duration) (release func(), err error) {
	return Lock(ctx, ConfigLockPath(root, iniPath), wait)
}
