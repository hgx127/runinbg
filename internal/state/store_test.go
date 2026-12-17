package state

import (
	"os"
	"path/filepath"
	"testing"

	"runinbg/internal/model"
)

func TestValidateID(t *testing.T) {
	valid := []string{"worker", "worker-1", "A_b.c9"}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Fatalf("ValidateID(%q): %v", id, err)
		}
	}
	invalid := []string{"", ".", "..", "CON", "com1", "trailing.", "with space", "../escape", `a\b`, "中文"}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Fatalf("ValidateID(%q) unexpectedly succeeded", id)
		}
	}
}

func TestWriteJSONAtomicallyReplacesState(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.json")
	if err := WriteJSON(path, model.State{ID: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, model.State{ID: "second"}); err != nil {
		t.Fatal(err)
	}
	var got model.State
	if err := ReadJSON(path, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "second" {
		t.Fatalf("state ID = %q", got.ID)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".tmp" {
			t.Fatalf("temporary state file remained: %s", entry.Name())
		}
	}
}

func TestFileLockPreventsConcurrentOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "job.lock")
	first, err := AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	if second, err := AcquireLock(path); err == nil {
		_ = second.Release()
		t.Fatal("second lock acquisition unexpectedly succeeded")
	}
}
