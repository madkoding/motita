package tui

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// folderTeller is a runner that knows the folder the conversation works in. It is a capability of
// its own, and not read from Config, because a client of an older gateway is not told the folder
// and its configuration then holds a default: the top bar would name a folder nothing runs in.
type folderTeller interface {
	// Folder is where the commands of the conversation run, "" when it is not known.
	Folder() string
}

// folderForms is the folder the conversation works in as the top bar can write it, the longest
// form first, and nil when it is not known.
func (t *TUI) folderForms() []string {
	teller, ok := t.Runner.(folderTeller)
	if !ok {
		return nil
	}
	dir := teller.Folder()
	if dir == "" {
		return nil
	}
	home, _ := os.UserHomeDir()
	return pathForms(dir, home)
}

// pathForms writes dir with home as "~", and then without its first folders, down to its own name:
// "~/code/shop/api", ".../shop/api", ".../api". The end is what tells one folder from another.
func pathForms(dir, home string) []string {
	sep := string(filepath.Separator)
	full := filepath.Clean(dir)
	// A home at the root of the disk would make every path one of its own.
	if home != "" && filepath.Dir(home) != filepath.Clean(home) {
		if rel, err := filepath.Rel(home, full); err == nil && filepath.IsLocal(rel) {
			full = filepath.Join("~", rel)
		}
	}
	// A folder may be named with anything, an escape sequence included, and this is drawn as it is.
	full = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, full)

	forms := []string{full}
	parts := strings.Split(full, sep)
	for i := 2; i < len(parts); i++ {
		forms = append(forms, "..."+sep+strings.Join(parts[i:], sep))
	}
	return forms
}
