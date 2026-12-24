package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tempPrefs is a settings file for one test. The window saves its queue in the
// background, so a save can still be running as a test ends; t.TempDir fails
// the test then ("directory not empty"), this waits a moment instead.
func tempPrefs(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ktl-prefs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 40 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
	})
	return filepath.Join(dir, "settings.json")
}
