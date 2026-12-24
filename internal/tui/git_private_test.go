package tui

import (
	"context"
	"strings"
	"testing"
)

// A git server motita speaks no API with is connected with its address, a user name and a password.
func TestGitConnectsAnyServer(t *testing.T) {
	r := newGitRig(t, nil, say("ana", "secret")...)
	r.tu.runGit(context.Background(), "connect http://10.0.0.5:3000/team/app.git")
	mustContain(t, r.say(), "Your user name on 10.0.0.5:3000:", "Your password or access token",
		"10.0.0.5:3000: connected as ana.")
	if got := r.say(); strings.Contains(got, "One-click") || strings.Contains(got, "Create a token") {
		t.Errorf("a plain server has no login page to speak of:\n%s", got)
	}
	if !r.connected("git@10.0.0.5_3000_http") {
		t.Error("the login was not stored")
	}
	r.tu.messages = nil
	r.tu.runGit(context.Background(), "repos")
	mustContain(t, r.say(), "10.0.0.5:3000 (ana)", "cannot list its repositories")
	r.tu.messages = nil
	r.tu.runGit(context.Background(), "disconnect http://10.0.0.5:3000")
	mustContain(t, r.say(), "10.0.0.5:3000 disconnected.")
}

func TestGitHostTakesAnAddress(t *testing.T) {
	r := newGitRig(t, nil)
	for arg, want := range map[string]string{
		"git.corp.io": "git@git.corp.io", "git:box": "git@box", "localhost:3000": "git@localhost_3000",
		"gitea:git.corp.io:8443": "gitea@git.corp.io_8443", "gitlab:http://git.corp.io": "gitlab@git.corp.io_http",
	} {
		if svc, err := r.tu.gitHost(arg); err != nil || svc.ID != want {
			t.Errorf("%s = %q, %v", arg, svc.ID, err)
		}
	}
}

func TestGitPlainServerCancelledAtEitherPrompt(t *testing.T) {
	for _, steps := range [][]scriptStep{{{"", false}}, {{"ana", true}, {"", false}}} {
		r := newGitRig(t, nil, steps...)
		r.tu.runGit(context.Background(), "connect git.corp.io")
		mustContain(t, r.say(), "cancelled: nothing was stored")
		if r.connected("git@git.corp.io") {
			t.Error("a cancelled login was stored")
		}
	}
}

func TestPrivateServerFailuresGetAHint(t *testing.T) {
	tu := newGitRig(t, nil).tu
	for msg, want := range map[string]string{
		"Host key verification failed.":                            "Run ssh to it",
		"SSL certificate problem: self-signed certificate":         "http.sslCAInfo",
		"git@h: Permission denied (publickey,password).":           "your own server",
		"fatal: Authentication failed for 'https://git.corp.io/a'": "/git connect",
	} {
		if got := tu.errorHint(errString(msg)); !strings.Contains(got, want) {
			t.Errorf("%s: %q", msg, got)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
