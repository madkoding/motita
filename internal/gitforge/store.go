package gitforge

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/oauth"
)

// credentialPrefix keeps a git login apart from the LLM logins that share the
// directory: "git-github.json" next to "copilot.json".
const credentialPrefix = "git-"

// Store keeps the git logins, one 0600 file per service, in the same directory as
// the LLM logins and with the same atomic writes.
type Store struct {
	// Dir is where the files live (config.AuthDir()).
	Dir string
	// HTTP is the transport of every request; nil means the package default.
	HTTP oauth.HTTPClient
	// Env resolves the OAuth applications of the services; nil is the process
	// environment.
	Env Lookup
	// Now is the clock the expiry is judged against; nil is time.Now.
	Now func() time.Time
	// Machine finds the logins this computer's git already has, used for a host nobody connected
	// in motita. Nil looks at the stored logins only.
	Machine *Machine
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s Store) key(svc Service) string { return credentialPrefix + svc.ID }

// Connected reports whether a login is stored for the service.
func (s Store) Connected(svc Service) bool {
	return oauth.HasCredential(s.Dir, s.key(svc))
}

// Save stores a login for the service. username is the account it belongs to.
func (s Store) Save(svc Service, tok oauth.Token, username string, basic bool) error {
	return oauth.SaveCredential(s.Dir, oauth.Credential{
		Provider:     s.key(svc),
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    tok.ExpiresAt,
		BaseURL:      svc.Host,
		Username:     username,
		Basic:        basic,
		// The client that issued the token is kept: renewing it needs the same one,
		// and the user may have changed the environment since.
		ClientID:     svc.Client.ID,
		ClientSecret: svc.Client.Secret,
	})
}

// Remove forgets the login. A missing one is not an error.
func (s Store) Remove(svc Service) error {
	return oauth.DeleteCredential(s.Dir, s.key(svc))
}

// Credential returns the login of a service: the one connected in motita, or else the
// one this computer's git has.
func (s Store) Credential(ctx context.Context, svc Service) (oauth.Credential, error) {
	cred, err := s.stored(ctx, svc)
	if IsNotConnected(err) && s.Machine != nil {
		return s.Machine.Login(ctx, svc)
	}
	return cred, err
}

// stored returns the login connected in motita, renewed first when its token is
// about to expire. A login that cannot be renewed is returned as it is: the host
// will refuse it, and that refusal is what the user needs to see.
func (s Store) stored(ctx context.Context, svc Service) (oauth.Credential, error) {
	cred, err := oauth.LoadCredential(s.Dir, s.key(svc))
	if err != nil {
		return oauth.Credential{}, err
	}
	if !cred.NeedsRefresh(s.now()) || cred.RefreshToken == "" {
		return cred, nil
	}
	client := oauth.Client{ID: cred.ClientID, Secret: cred.ClientSecret}
	tok, err := oauth.RefreshAccessToken(ctx, s.HTTP, svc.Endpoints, client, cred.RefreshToken)
	if err != nil {
		return cred, nil
	}
	cred.AccessToken, cred.RefreshToken, cred.ExpiresAt = tok.AccessToken, tok.RefreshToken, tok.ExpiresAt
	// Failing to persist the renewed token must not fail the caller that holds a
	// good one now; the next call renews again.
	_ = oauth.SaveCredential(s.Dir, cred)
	return cred, nil
}

// All is every service a login is stored for, plus the four public hosts whether
// or not they are connected: the settings screen lists them all.
func (s Store) All() []Service {
	all := Defaults(s.Env)
	have := map[string]bool{}
	for _, d := range all {
		have[d.ID] = true
	}
	matches, _ := filepath.Glob(filepath.Join(s.Dir, credentialPrefix+"*@*.json"))
	for _, m := range matches {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), credentialPrefix), ".json")
		kind, host, _ := strings.Cut(id, "@")
		// Custom answers a default host with the default service, so the id is
		// checked after it: a stray "gitlab@gitlab.com" file must not list GitLab twice.
		if svc, err := Custom(Kind(kind), addressOfID(host), s.Env); err == nil && !have[svc.ID] {
			have[svc.ID] = true
			all = append(all, svc)
		}
	}
	return all
}

// ByID finds a service by its id among All.
func (s Store) ByID(id string) (Service, bool) {
	for _, svc := range s.All() {
		if svc.ID == id {
			return svc, true
		}
	}
	return Service{}, false
}

// at finds the service of a host. When there are several, for a server that is on http and https or
// was connected twice, the one of the scheme asked for comes first and then one that has an API.
// exact is false for an ssh remote, whose port is not the one the service was connected on: any
// service of the machine is it.
func (s Store) at(host string, insecure, exact bool) (Service, bool) {
	var found Service
	best := 0
	for _, svc := range s.All() {
		if svc.Host != host && (exact || hostOnly(svc.Host) != host) {
			continue
		}
		rank := 1
		if svc.Insecure == insecure {
			rank += 2
		}
		if svc.HasAPI() {
			rank++
		}
		if rank > best {
			found, best = svc, rank
		}
	}
	return found, best > 0
}

// isWeb reports whether a repository address is an http(s) one.
func isWeb(raw string) bool {
	raw = strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://")
}

// remoteHost is the host of a repository address, whatever its path looks like, and whether it is
// reached over http. It is "" for an address with no host, such as a folder.
func remoteHost(raw string) (host string, insecure bool) {
	if host, insecure, ok := splitAddress(raw); ok && isWeb(raw) {
		return host, insecure
	}
	if _, rest, ok := strings.Cut(raw, "://"); ok {
		rest, _, _ = strings.Cut(rest, "/")
		return strings.ToLower(hostOnly(rest[strings.LastIndexByte(rest, '@')+1:])), false
	}
	host, _, ok := strings.Cut(strings.TrimSpace(raw), ":")
	if !ok || strings.ContainsAny(host, `/\`) {
		return "", false
	}
	return strings.ToLower(host[strings.LastIndexByte(host, '@')+1:]), false
}

// HostOf is the host of a repository's address, with its port when it is an http(s) one on a port of
// its own. It is "" for a repository in a folder.
func HostOf(raw string) string {
	host, _ := remoteHost(raw)
	return host
}

// ForRemote finds the service whose API a repository address is on. ErrNoService is the answer for
// every address of a server motita speaks no API with, whatever the address looks like: a plain git
// server names its repositories as it likes. The Remote then has the host and, when it could be
// read, the path; the service is the one that signs git in to the host, when there is one.
func (s Store) ForRemote(raw string) (Service, Remote, error) {
	host, insecure := remoteHost(raw)
	svc, ok := s.at(host, insecure, isWeb(raw))
	r, err := ParseRemote(raw)
	if !ok || !svc.HasAPI() {
		r.Host = host
		return svc, r, ErrNoService
	}
	if err != nil {
		return Service{}, Remote{}, err
	}
	return svc, r, nil
}

// Account is what the settings screen shows for one service.
type Account struct {
	Service   Service
	Connected bool
	Username  string
	// Machine is true when the host is not connected in motita and this computer's git has a login
	// for it, which motita then uses. MachineAccounts fills it.
	Machine bool
}

// retiredServices are providers motita no longer offers. A login saved for one is a token
// nothing will ever use, so it is deleted rather than left on disk.
var retiredServices = []string{"codeberg"}

// Accounts lists every service and who the user is on it.
func (s Store) Accounts() []Account {
	for _, id := range retiredServices {
		_ = oauth.DeleteCredential(s.Dir, credentialPrefix+id)
	}
	var out []Account
	for _, svc := range s.All() {
		a := Account{Service: svc}
		if cred, err := oauth.LoadCredential(s.Dir, s.key(svc)); err == nil &&
			(cred.AccessToken != "" || cred.RefreshToken != "") {
			a.Connected, a.Username = true, cred.Username
		}
		out = append(out, a)
	}
	return out
}

// MachineAccounts is Accounts plus, for each host that is not connected, whether this computer's git
// has a login for it. It asks the user's credential helpers, so it is for a screen somebody opened.
func (s Store) MachineAccounts(ctx context.Context) []Account {
	out := s.Accounts()
	if s.Machine == nil {
		return out
	}
	for i := range out {
		if out[i].Connected {
			continue
		}
		if cred, err := s.Machine.Login(ctx, out[i].Service); err == nil {
			out[i].Machine, out[i].Username = true, cred.Username
		}
	}
	return out
}

// IsNotConnected reports whether err means "no login stored".
func IsNotConnected(err error) bool { return errors.Is(err, oauth.ErrNoCredential) }

// IsLoginFile reports whether name, a file in the logins directory, is a git login: what the
// credential helper reads, as opposed to a model provider's login stored beside it.
func IsLoginFile(name string) bool {
	return strings.HasPrefix(name, credentialPrefix) && strings.HasSuffix(name, ".json")
}
