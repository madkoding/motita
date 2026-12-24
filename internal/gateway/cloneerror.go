package gateway

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/madkoding/motita/internal/gitforge"
)

// The machine-readable reasons a remote could not be read, for the ones the person can put right.
// The client says each in its own language, with the host and the command that come along.
const (
	// errGitAuthRequired: a login is missing or was refused. The client offers to connect the host,
	// then repeats what it asked.
	errGitAuthRequired = "git_auth_required"
	// errGitSSHKey: the server does not accept the computer's SSH key. No login helps with that.
	errGitSSHKey = "git_ssh_key"
	// errGitHostKey: ssh has never seen the server and there is no terminal to accept it in.
	errGitHostKey = "git_host_key"
	// errGitHostKeyChanged: the server is not the one ssh knew by that name.
	errGitHostKeyChanged = "git_host_key_changed"
	// errGitCertificate: the server's certificate comes from an authority the computer does not trust.
	errGitCertificate = "git_certificate"
)

// writeCloneError answers a failed clone. A refusal the person can put right is not a generic bad
// gateway: it has a code, the host it is about and, when there is one, the command that fixes it.
func (s *Server) writeCloneError(w http.ResponseWriter, gitURL string, err error) {
	msg := strings.ToLower(err.Error())
	host := gitforge.HostOf(gitURL)
	resp := map[string]string{"host": host}
	switch {
	case strings.Contains(msg, "remote host identification has changed"):
		resp["code"] = errGitHostKeyChanged
		resp["command"] = "ssh-keygen -R " + sshKnownName(gitURL)
		resp["error"] = host + " is not the server ssh knew by that name. If it was reinstalled, forget the old key with `" +
			resp["command"] + "` and try again"
	case strings.Contains(msg, "host key verification failed"):
		resp["code"] = errGitHostKey
		resp["command"] = sshCommand(gitURL)
		resp["error"] = "this computer has never connected to " + host + ", so ssh does not trust it yet: run `" +
			resp["command"] + "` once in a terminal, check the key it shows and accept it, then try again"
	case isCertificateFailure(msg):
		resp["code"] = errGitCertificate
		resp["command"] = "git config --global http.https://" + host + "/.sslCAInfo /path/to/ca.pem"
		resp["error"] = "this computer does not trust the certificate of " + host + ": tell git which authority signed it with `" +
			resp["command"] + "` and try again"
	case isGitAuthFailure(msg) && isSSHAddress(gitURL):
		resp["code"] = errGitSSHKey
		resp["error"] = host + " does not let the SSH key of this computer read this repository: add its public key to " +
			"your account there, or use the https:// address of the repository"
	case isGitAuthFailure(msg):
		resp["code"] = errGitAuthRequired
		resp["error"] = "git was not allowed to read this repository with the logins and keys of this computer: " +
			"connect your account and try again"
		s.nameLogin(resp, gitURL)
	default:
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusConflict, resp)
}

// nameLogin adds to an answer which login is missing: the id of a host motita knows, or the kind and
// the address to connect a server of the person's own with.
func (s *Server) nameLogin(resp map[string]string, gitURL string) {
	st := s.gitStore()
	if st == nil {
		return
	}
	svc, err := st.ForClone(gitURL)
	if err != nil {
		return
	}
	if _, known := st.ByID(svc.ID); known {
		resp["service"] = svc.ID
		return
	}
	resp["kind"], resp["host"] = string(svc.Kind), svc.Address()
}

// isSSHAddress reports whether git reaches an address with ssh: an ssh:// URL or the scp form.
func isSSHAddress(gitURL string) bool {
	if scheme, _, ok := strings.Cut(gitURL, "://"); ok {
		return strings.EqualFold(scheme, "ssh")
	}
	return !filepath.IsAbs(gitURL)
}

// sshTarget is the user@host of an ssh address and its port, "" for the usual one.
func sshTarget(gitURL string) (target, port string) {
	if u, err := url.Parse(gitURL); err == nil && u.Host != "" {
		target = u.Hostname()
		if name := u.User.Username(); name != "" {
			target = name + "@" + target
		}
		return target, u.Port()
	}
	target, _, _ = strings.Cut(gitURL, ":")
	return target, ""
}

// plainTarget is a target as it can be put in a command somebody will copy into a terminal: an
// address with a character a shell acts on gives a placeholder.
func plainTarget(target string) string {
	if strings.HasPrefix(target, "-") || strings.ContainsFunc(target, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r))
	}) {
		return "user@host"
	}
	return target
}

// sshCommand is the command that connects to the server of an ssh address.
func sshCommand(gitURL string) string {
	target, port := sshTarget(gitURL)
	target = plainTarget(target)
	if port != "" {
		return "ssh -p " + port + " " + target
	}
	return "ssh " + target
}

// sshKnownName is the name known_hosts keeps the server of an ssh address under.
func sshKnownName(gitURL string) string {
	target, port := sshTarget(gitURL)
	host := plainTarget(target[strings.LastIndexByte(target, '@')+1:])
	if port != "" {
		return "'[" + host + "]:" + port + "'"
	}
	return host
}

// isCertificateFailure recognises, in lower case, git's refusals of a server's certificate, in the
// words of the TLS libraries it is built with.
func isCertificateFailure(msg string) bool {
	return containsAny(msg, "ssl certificate problem", "certificate verification failed", "certificate verify failed",
		"unable to get local issuer certificate", "schannel: next initializesecuritycontext failed")
}

// isGitAuthFailure recognises git's refusals for credentials. They are matched on
// wording, which git localises, so the variables that make git's output English
// are set by the caller.
func isGitAuthFailure(msg string) bool {
	return containsAny(strings.ToLower(msg), "authentication failed", "could not read username", "could not read password",
		"terminal prompts disabled", "http basic: access denied", "invalid username or password", "repository not found",
		"permission denied (")
}

func containsAny(s string, parts ...string) bool {
	for _, p := range parts {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}
