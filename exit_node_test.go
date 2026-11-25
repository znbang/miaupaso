package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreateExitNodeKeyCreatesAndReuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tailcat", "keys", "default.private.json")

	created, err := loadOrCreateExitNodeKey(path)
	if err != nil {
		t.Fatalf("loadOrCreateExitNodeKey() create failed: %v", err)
	}
	if created.Private.IsZero() {
		t.Fatal("created key has zero Private")
	}
	if created.Public.RegionID != -1 {
		t.Fatalf("created key RegionID = %d, want -1", created.Public.RegionID)
	}

	reloaded, err := loadOrCreateExitNodeKey(path)
	if err != nil {
		t.Fatalf("loadOrCreateExitNodeKey() reload failed: %v", err)
	}
	if !reloaded.Private.Equal(created.Private) {
		t.Fatalf("reloaded key != created key")
	}
}

func TestLoadOrCreateExitNodeKeyDoesNotOverwriteCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "default.private.json")
	original := []byte("{not-json")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatalf("WriteFile() failed: %v", err)
	}

	if _, err := loadOrCreateExitNodeKey(path); err == nil {
		t.Fatal("loadOrCreateExitNodeKey() expected error for corrupt file, got nil")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() failed: %v", err)
	}
	if string(after) != string(original) {
		t.Fatalf("corrupt file was modified: got %q, want %q", after, original)
	}
}
