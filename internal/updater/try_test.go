package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// saysItIs is an Updater.Try for payloads that are not programs.
func saysItIs(tag string) func(context.Context, string) (string, error) {
	return func(context.Context, string) (string, error) { return "motita " + tag + " (linux/amd64)\n", nil }
}

// A download that does not start, or says it is another version, is never put in the place of the
// motita that works, and the answer says why.
func TestADownloadThatDoesNotRunIsNotInstalled(t *testing.T) {
	for want, try := range map[string]func(context.Context, string) (string, error){
		"does not run on this system": nil, // the payload is text: running it for real fails
		"bad libc":                    func(context.Context, string) (string, error) { return "", errors.New("bad libc") },
		"not v0.7.0":                  saysItIs("v0.7.0-rc1"),
	} {
		srv, release := newUpdateServer(t, "linux", "amd64")
		dir := t.TempDir()
		target := filepath.Join(dir, "motita")
		if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}
		u := &Updater{Goos: "linux", Goarch: "amd64", ExePath: target, HTTPClient: srv.Client(),
			AssetHosts: testHosts, Try: try}
		err := u.DownloadAndInstall(context.Background(), &release, func(ProgressEvent) {})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
		if got, _ := os.ReadFile(target); string(got) != "old" {
			t.Errorf("%s: the working binary was replaced by %q", want, got)
		}
		if left, _ := os.ReadDir(dir); len(left) != 1 {
			t.Errorf("%s: the refused download was left behind: %v", want, left)
		}
		srv.Close()
	}
}

// The versions a build prints with and without its v are the same one.
func TestTheVersionADownloadPrintsIsRead(t *testing.T) {
	for _, said := range []string{"v1.2.3", "1.2.3"} {
		u := &Updater{Try: saysItIs(said)}
		if err := u.tryBinary(context.Background(), "x", "v1.2.3"); err != nil {
			t.Errorf("%s: %v", said, err)
		}
	}
}

// A real program is run with -version, also when another process still has it open for a moment.
func TestTheDownloadIsRunForReal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "motita")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"motita v1.2.3 $1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	busy, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(150*time.Millisecond, func() { _ = busy.Close() })
	out, err := runVersion(context.Background(), path)
	if err != nil || out != "motita v1.2.3 -version\n" {
		t.Errorf("out = %q, err = %v", out, err)
	}
}

// The binary an update replaces is kept beside it, runnable, so a rename undoes the update; the one
// kept by the update before is dropped.
func TestTheReplacedBinaryIsKept(t *testing.T) {
	noLinks := func(string, string) error { return errors.New("no hard links here") }
	for name, how := range map[string]func(string, string) error{"linked": os.Link, "copied": noLinks} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func(was func(string, string) error) func() { return func() { link = was } }(link))
			link = how
			dir := t.TempDir()
			target := filepath.Join(dir, "motita")
			for file, text := range map[string]string{"motita": "v2", "motita.old": "v1", "new": "v3"} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := (&Updater{Goos: "linux", ExePath: target}).install(filepath.Join(dir, "new")); err != nil {
				t.Fatal(err)
			}
			now, _ := os.ReadFile(target)
			kept, _ := os.ReadFile(target + ".old")
			if string(now) != "v3" || string(kept) != "v2" {
				t.Errorf("motita is %q and motita.old %q, want v3 and v2", now, kept)
			}
			if info, err := os.Stat(target + ".old"); err != nil || info.Mode().Perm()&0o100 == 0 {
				t.Errorf("the kept binary must be runnable: %v, %v", info, err)
			}
		})
	}
}
