//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

type workerIdentity struct {
	Server string `json:"server"`
	User   string `json:"user_id"`
	Tenant uint64 `json:"tenant_id"`
	ID     string `json:"device_id"`
}

type workerState struct {
	root *os.Root
	lock *os.File
}

// 私有状态目录只存已验证的设备 ID；进程持锁直到退出，防止重复轮换凭据。
func openState(dir string) (*workerState, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("WEKNORA_WORKSPACE_STATE_DIR must be an absolute private directory")
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("worker state directory must be owned by the worker with permissions 0700")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, errors.New("worker state directory changed while opening")
	}
	lock, err := root.OpenFile("lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	state := &workerState{root: root, lock: lock}
	info, err = lock.Stat()
	if err != nil || !info.Mode().IsRegular() || unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		state.close()
		return nil, errors.New("worker state directory cannot be locked; use one directory per worker")
	}
	return state, nil
}

func (state *workerState) close() {
	_ = state.lock.Close()
	_ = state.root.Close()
}

func (state *workerState) deviceID(expected workerIdentity) (string, error) {
	file, err := state.root.OpenFile("device.json", os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	const maxIdentityBytes = 8 << 10
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxIdentityBytes || info.Mode().Perm()&0o077 != 0 {
		return "", errors.New("invalid worker device state file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxIdentityBytes+1))
	var saved workerIdentity
	if err != nil || len(data) > maxIdentityBytes || json.Unmarshal(data, &saved) != nil || uuid.Validate(saved.ID) != nil {
		return "", errors.New("invalid worker device state file")
	}
	if saved.Server != expected.Server || saved.User != expected.User || saved.Tenant != expected.Tenant {
		return "", errors.New("worker device state belongs to another server, user or tenant")
	}
	return saved.ID, nil
}

func (state *workerState) save(identity workerIdentity) error {
	name := "device-" + uuid.NewString() + ".tmp"
	file, err := state.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer state.root.Remove(name)
	err = json.NewEncoder(file).Encode(identity)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := state.root.Rename(name, "device.json"); err != nil {
		return err
	}
	dir, err := state.root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
