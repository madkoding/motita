package gitx

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// What git ignores is left out; everything else, tracked or not, is listed.
func TestListedFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := ListedFiles(context.Background(), dir); err == nil {
		t.Error("a directory outside any repository has no list")
	}
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{".gitignore": "*.o\n", "a b.c": "", "a.o": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ListedFiles(context.Background(), dir)
	if err != nil || !got["a b.c"] || !got[".gitignore"] || got["a.o"] {
		t.Errorf("listed = %v, %v", got, err)
	}
}
