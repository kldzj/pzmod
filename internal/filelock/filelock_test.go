package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLockExcludesAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "x.lock")
	release, err := Lock(context.Background(), path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(context.Background(), path, 50*time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Lock while held: err = %v; want ErrBusy", err)
	}
	done := make(chan error, 1)
	go func() {
		r, err := Lock(context.Background(), path, 2*time.Second)
		if err == nil {
			r()
		}
		done <- err
	}()
	time.Sleep(60 * time.Millisecond)
	release()
	if err := <-done; err != nil {
		t.Fatalf("waiter should get the lock once released: %v", err)
	}
}

func TestLockHonoursContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	release, err := Lock(context.Background(), path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Lock(ctx, path, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v; want context.Canceled", err)
	}
}

func TestConfigLockPathSameFile(t *testing.T) {
	dir := t.TempDir()
	ini := filepath.Join(dir, "servertest.ini")
	if err := os.WriteFile(ini, nil, 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.ini")
	if err := os.Symlink(ini, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	root := t.TempDir()
	if ConfigLockPath(root, ini) != ConfigLockPath(root, link) {
		t.Error("a symlink and its target must share one lock")
	}
	if ConfigLockPath(root, ini) == ConfigLockPath(root, filepath.Join(dir, "other.ini")) {
		t.Error("different files must not share a lock")
	}
}

func TestLockReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	path := filepath.Join(t.TempDir(), "x.lock")
	if err := os.WriteFile(path, nil, 0444); err != nil { // as if another user made it
		t.Fatal(err)
	}
	release, err := Lock(context.Background(), path, time.Second)
	if err != nil {
		t.Fatalf("a lock file we can only read should still lock: %v", err)
	}
	defer release()
	if _, err := Lock(context.Background(), path, 50*time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Errorf("second Lock: err = %v; want ErrBusy", err)
	}
}

func TestLockUnavailable(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0644); err != nil {
		t.Fatal(err)
	}
	// The lock folder can't be created under a regular file.
	if _, err := Lock(context.Background(), filepath.Join(blocker, "locks", "x.lock"), time.Second); !errors.Is(err, ErrUnavailable) {
		t.Errorf("err = %v; want ErrUnavailable", err)
	}
}
