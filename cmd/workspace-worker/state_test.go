//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestWorkerStatePersistsOnlyWithinScope(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "worker")
	state, err := openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := openState(dir); err == nil {
		other.close()
		state.close()
		t.Fatal("second worker could share the same state")
	}
	expected := workerIdentity{Server: "https://example.com", User: "owner", Tenant: 2, ID: uuid.NewString()}
	err = state.save(expected)
	state.close()
	if err != nil {
		t.Fatal(err)
	}

	state, err = openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer state.close()
	if id, err := state.deviceID(expected); err != nil || id != expected.ID {
		t.Fatalf("stable device identity: %q, %v", id, err)
	}
	expected.Tenant++
	if _, err := state.deviceID(expected); err == nil {
		t.Fatal("reused a device ID in a different tenant")
	}
}

func TestWorkerStateRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if state, err := openState(alias); err == nil {
		state.close()
		t.Fatal("accepted a symbolic link as the state directory")
	}
}
