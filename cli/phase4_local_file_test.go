package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPhase4LocalJSONSelectsRegularFileWithinParent(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "input.json")
	if err := os.WriteFile(file, []byte(`{"name":"fixture"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, dir} {
		var data map[string]any
		err := readPhase4IntegrationJSON(path, &data)
		if path == file && (err != nil || data["name"] != "fixture") {
			t.Fatalf("regular file = %v, error = %v", data, err)
		}
		if path == dir && err == nil {
			t.Fatal("directory accepted as JSON input")
		}
	}
	link := filepath.Join(t.TempDir(), "outside.json")
	if err := os.Symlink(file, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	var data map[string]any
	if err := readPhase4IntegrationJSON(link, &data); err == nil {
		t.Fatal("followed a symlink outside the selected parent")
	}
}
