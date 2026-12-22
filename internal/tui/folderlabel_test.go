package tui

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// folderRunner is a runner that knows where the conversation works.
type folderRunner struct {
	*fakeRunner
	folder string
}

func (r folderRunner) Folder() string { return r.folder }

// topBar is the top bar of an interface working in folder, w columns wide.
func topBar(t *testing.T, folder string, w int) string {
	t.Helper()
	ui := newFakeTUI("", folderRunner{&fakeRunner{}, folder})
	ui.Version = "v1.2.3"
	lines := ui.statusLines(w)
	if len(lines) != 1 || visibleLen(lines[0]) >= w {
		t.Fatalf("at %d columns the top bar is %q", w, lines)
	}
	return lines[0]
}

// TestTheTopBarNamesTheFolder: whole when there is room, then without its first folders, then in
// place of the reasoning level, and not at all when its own name does not fit.
func TestTheTopBarNamesTheFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	folder := filepath.Join(home, "code", "shop", "api")
	whole, last := filepath.Join("~", "code", "shop", "api"), filepath.Join("...", "api")

	wide := topBar(t, folder, 120)
	if !strings.Contains(wide, "v1.2.3  "+whole+" ") || !strings.Contains(wide, "reasoning") {
		t.Errorf("wide: %q", wide)
	}

	var shortened, leaner bool
	for w := 119; w >= minWidth; w-- {
		bar := topBar(t, folder, w)
		if !strings.Contains(bar, "gpt-4o-mini") {
			t.Fatalf("at %d columns the folder pushed the model out: %q", w, bar)
		}
		if strings.Contains(bar, last) {
			shortened = true
			leaner = leaner || !strings.Contains(bar, "reasoning")
		}
	}
	if !shortened || !leaner {
		t.Errorf("shortened %v, in place of the reasoning level %v", shortened, leaner)
	}

	long := strings.Repeat("x", 200)
	if bar := topBar(t, filepath.Join(home, long), 100); strings.Contains(bar, "xx") || !strings.Contains(bar, "reasoning") {
		t.Errorf("a name that does not fit: %q", bar)
	}
	if bar := topBar(t, "", 100); strings.Contains(bar, "~") || strings.Contains(bar, "...") {
		t.Errorf("a folder nobody said was drawn: %q", bar)
	}
}

// TestTheFolderKeepsTheFilterInSight: what the conversation is filtered by is not what makes way.
func TestTheFolderKeepsTheFilterInSight(t *testing.T) {
	ui := newFakeTUI("", folderRunner{&fakeRunner{}, filepath.Join(t.TempDir(), "api")})
	ui.query = "needle"
	for w := 120; w >= 70; w-- {
		if bar := ui.statusLines(w)[0]; strings.Contains(bar, "api") && !strings.Contains(bar, "needle") {
			t.Fatalf("at %d columns: %q", w, bar)
		}
	}
}

func TestPathForms(t *testing.T) {
	p := filepath.FromSlash
	for _, tc := range []struct {
		dir, home string
		want      []string
	}{
		{"/home/ana", "/home/ana", []string{"~"}},
		{"/home/ana/api", "/home/ana", []string{"~/api"}},
		{"/home/ana/code/api", "/home/ana", []string{"~/code/api", ".../api"}},
		{"/home/anabel/api", "/home/ana", []string{"/home/anabel/api", ".../anabel/api", ".../api"}},
		{"/srv", "", []string{"/srv"}},
		// A service account's home can be the root of the disk.
		{"/srv/api", "/", []string{"/srv/api", ".../api"}},
		// A name is drawn, never obeyed.
		{"/srv/a\x1b[2Jb\n", "", []string{"/srv/a?[2Jb?", ".../a?[2Jb?"}},
	} {
		var want []string
		for _, w := range tc.want {
			want = append(want, p(w))
		}
		if got := pathForms(p(tc.dir), p(tc.home)); !reflect.DeepEqual(got, want) {
			t.Errorf("pathForms(%q, %q) = %q, want %q", tc.dir, tc.home, got, want)
		}
	}
}
