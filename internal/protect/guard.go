package protect

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// WHY A GUARD AND NOT A WALL.
//
// The kernel cannot keep these files on its own. Landlock only grants, and a grant on a directory
// covers all of it: to leave `.git/hooks` out, `.git` itself could not be granted, and git makes
// `index.lock`, `HEAD.lock` and `config.lock` right there. The configuration cannot be left out at
// all, because an ordinary `git checkout -b` with an upstream writes it, through that same lock and
// a rename. So the files are remembered before a command nobody approved, and looked at once it and
// everything it started are gone: what git would run is put back, what it would not (a branch's
// upstream, a name) stays. It works the same on every platform.
//
// Nothing the command wrote is lost: it is moved aside, where git does not look.

// Watch remembers the controls of git under each of roots: its own repository, the ones in its
// folders, and the configuration git reads there when it is a home. The function it returns puts back
// what changed since and names it. An empty root is skipped.
//
// Runs overlap, and the second must not take for good what the first just wrote: while a root is
// watched, everyone who watches it shares what the first one saw.
func Watch(roots ...string) (undo func() []string) {
	var held []*watched
	for _, root := range roots {
		if root != "" {
			held = append(held, hold(filepath.Clean(root)))
		}
	}
	return func() []string {
		var undone []string
		for _, w := range held {
			undone = append(undone, w.release()...)
		}
		return undone
	}
}

// watched is a root while at least one run is watching it.
type watched struct {
	root   string
	runs   int
	before state
}

var (
	watchedMu sync.Mutex
	watching  = map[string]*watched{}
)

func hold(root string) *watched {
	watchedMu.Lock()
	defer watchedMu.Unlock()
	w := watching[root]
	if w == nil {
		w = &watched{root: root, before: look(root)}
		watching[root] = w
	}
	w.runs++
	return w
}

func (w *watched) release() []string {
	watchedMu.Lock()
	defer watchedMu.Unlock()
	w.runs--
	if w.runs == 0 {
		delete(watching, w.root)
	}
	return w.putBack(look(w.root))
}

// file is a control as it was found: what kind of file it is, and its text or where it points. Of a
// directory only that it is one counts.
type file struct {
	mode fs.FileMode
	text string
}

// state is the controls under a root, by their path from it (with slashes).
type state map[string]file

// look finds the controls under root.
func look(root string) state {
	found := state{}
	if info, err := os.Stat(root); err == nil {
		openUp(info.Mode(), func(mode fs.FileMode) error { return os.Chmod(root, mode) })
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return found
	}
	defer dir.Close()
	found.add(dir, gitDir)
	for _, name := range homeConfigs {
		found.add(dir, name)
	}
	for _, name := range names(dir, ".") {
		if info, err := dir.Lstat(name); err == nil && info.IsDir() {
			found.add(dir, name+"/"+gitDir)
		}
	}
	return found
}

// openUp gives the owner back the use of a folder, so taking it away does not hide what is in it.
func openUp(mode fs.FileMode, chmod func(fs.FileMode) error) {
	if mode.Perm()&0o700 != 0o700 {
		_ = chmod(mode.Perm() | 0o700)
	}
}

// homeConfigs are where git looks for a person's configuration in a home.
var homeConfigs = []string{".gitconfig", ".config/git/config"}

// add records the file at name and, when it is a directory, the controls inside it.
func (s state) add(dir *os.Root, name string) {
	info, err := dir.Lstat(name)
	if err != nil {
		return
	}
	f := file{mode: info.Mode()}
	switch f.mode.Type() {
	case fs.ModeDir:
		openUp(f.mode, func(mode fs.FileMode) error { return dir.Chmod(name, mode) })
		f.mode = fs.ModeDir
		for _, child := range names(dir, name) {
			if below := name + "/" + child; watchedInside(dir, below) {
				s.add(dir, below)
			}
		}
	case fs.ModeSymlink:
		f.mode = fs.ModeSymlink
		f.text, _ = dir.Readlink(name)
	case 0:
		text, _ := dir.ReadFile(name)
		f.text = string(text)
	default:
		// A socket, a pipe or a device: that it is one is all there is to compare.
	}
	s[name] = f
}

// names are the entries of a directory, none when it cannot be listed.
func names(dir *os.Root, name string) []string {
	entries, _ := fs.ReadDir(dir.FS(), name)
	list := make([]string, 0, len(entries))
	for _, e := range entries {
		list = append(list, e.Name())
	}
	return list
}

// watchedInside reports whether name, inside a git directory, is a control or a folder on the way to
// one: a submodule's git directory is as deep in `modules` as its path is.
func watchedInside(dir *os.Root, name string) bool {
	parts := insideGit(name)
	if controls(parts) {
		return true
	}
	last := parts[len(parts)-1]
	if parts[0] != "modules" && parts[0] != "worktrees" || last == "objects" || last == "refs" || last == "logs" {
		return false
	}
	for i := 2; i < len(parts); i++ {
		if parts[0] == "modules" && controls(parts[i:]) {
			return true
		}
	}
	info, err := dir.Lstat(name)
	return err == nil && info.IsDir()
}

// insideGit is the part of a control's name below its git directory; nothing for the directory
// itself and for a home's configuration.
func insideGit(name string) []string {
	parts := split(name)
	if i := slices.Index(parts, gitDir); i >= 0 {
		return parts[i+1:]
	}
	return nil
}

// putBack undoes, in the root, each change from what it was that git would obey, and names them.
// What it accepts becomes what the runs still going are compared with.
func (w *watched) putBack(now state) []string {
	all := maps.Clone(w.before)
	maps.Copy(all, now)
	next := maps.Clone(w.before)
	var undone []string
	for _, name := range slices.Sorted(maps.Keys(all)) {
		old, had := w.before[name]
		cur, has := now[name]
		switch {
		case had == has && old == cur:
		case !w.accepts(name, now):
			undone = append(undone, w.restore(name, old, had))
		case has:
			next[name] = cur
		default:
			delete(next, name)
		}
	}
	w.before = next
	return undone
}

// accepts reports whether the change to name since the first look is one git does not obey.
func (w *watched) accepts(name string, now state) bool {
	old, had := w.before[name]
	cur, has := now[name]
	repo, inside, inRepo := cutRepo(name)
	parts := insideGit(name)
	switch {
	case inRepo && (name == repo && !has || name != repo && !now[repo].mode.IsDir()):
		return true // the whole repository was moved or deleted: there is no git to obey anything
	case !has:
		// A folder's files are looked at one by one, and a submodule or a worktree may go.
		return old.mode.IsDir() || len(parts) > 0 && (parts[0] == "modules" || parts[0] == "worktrees")
	case cur.mode.IsDir():
		return !had
	case !had && w.knows(inside, cur):
		return true // the repository was renamed
	case !cur.mode.IsRegular():
		return false
	case inRepo && len(parts) == 0:
		return !had && pointsIntoGit(cur.text)
	default:
		return acceptsFile(parts, old, cur, had)
	}
}

// acceptsFile is accepts for a regular file, parts being its place in the git directory.
func acceptsFile(parts []string, old, cur file, had bool) bool {
	last := "config" // a home's
	if len(parts) > 0 {
		last = parts[len(parts)-1]
	}
	switch {
	case slices.Contains(parts, "hooks"):
		return strings.HasSuffix(last, ".sample")
	case last == "config" || last == worktreeConfig:
		return harmlessChange(old.text, cur.text, len(parts) > 0 && parts[0] == "modules")
	case last == commonDir:
		return strings.TrimSpace(cur.text) == "../.." && len(parts) == 3
	default:
		return !had && last == "exclude" // the info/exclude every new repository starts with
	}
}

// cutRepo divides a control's name after its `.git`: the repository's git directory and the rest.
func cutRepo(name string) (repo, inside string, ok bool) {
	before, after, found := strings.Cut("/"+name+"/", "/"+gitDir+"/")
	return strings.TrimPrefix(before+"/"+gitDir, "/"), after, found
}

// knows reports whether another repository of the root already had this very file.
func (w *watched) knows(inside string, f file) bool {
	for name, had := range w.before {
		if _, in, ok := cutRepo(name); ok && in != "" && in == inside && had == f {
			return true
		}
	}
	return false
}

// pointsIntoGit reports whether the text of a `.git` file leads to a worktree or a submodule that a
// repository keeps, as git writes it.
func pointsIntoGit(text string) bool {
	text = filepath.ToSlash(strings.TrimSpace(text))
	return strings.Contains(text, "/.git/worktrees/") || strings.Contains(text, ".git/modules/")
}

// asideDir is the folder of a git directory that keeps what was undone.
const asideDir = "motita-undone"

// clock names what is moved aside.
var clock = time.Now

// restore moves what is at name aside, puts back what was there and says so, naming its full path.
// It works through the root, so no link the command left leads it out.
func (w *watched) restore(name string, old file, had bool) string {
	full := filepath.Join(w.root, filepath.FromSlash(name))
	dir, err := os.OpenRoot(w.root)
	if err != nil {
		return fmt.Sprintf("%s (it could not be put back: %v)", full, err)
	}
	defer dir.Close()
	stamp := clock().UTC().Format("20060102T150405.000000")
	aside := name + "-" + asideDir + "-" + stamp
	repo, inside, ok := cutRepo(name)
	if ok && inside != "" {
		aside = path.Join(repo, asideDir, stamp, inside)
		_ = dir.MkdirAll(path.Dir(aside), 0o700)
	}
	if dir.Rename(name, aside) != nil {
		err = dir.RemoveAll(name)
	}
	if had && (name != repo || !old.mode.IsDir()) { // a repository that was moved is not made up again
		err = old.write(dir, name)
	}
	if err != nil {
		return fmt.Sprintf("%s (it could not be put back: %v)", full, err)
	}
	return full
}

// write makes the file again at name.
func (f file) write(dir *os.Root, name string) error {
	if f.mode.IsDir() {
		return dir.MkdirAll(name, 0o755)
	}
	if err := dir.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	if f.mode.Type() == fs.ModeSymlink {
		return dir.Symlink(f.text, name)
	}
	if err := dir.WriteFile(name, []byte(f.text), f.mode.Perm()); err != nil {
		return err
	}
	return dir.Chmod(name, f.mode.Perm())
}
