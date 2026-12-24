package gitforge

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/madkoding/motita/internal/oauth"
)

// A server motita was not told about can still be one whose API it speaks: a GitLab or a Gitea on a
// company's own address looks like any other from its URL. This file is how it is told apart, by
// asking the server itself. Only a server its user has a login for is asked: a repository's
// address alone, which anybody can write, never makes motita call it.

// recognizeTimeout bounds the questions to one server, all of them together.
const recognizeTimeout = 10 * time.Second

// probe is where one kind of server says what it is, without a login.
type probe struct {
	kind Kind
	path string
	is   func(status int, h http.Header, body probeAnswer) bool
}

// probeAnswer is the part of a server's answer that tells it apart.
type probeAnswer struct {
	Version string `json:"version"`
	Message string `json:"message"`
}

// probes are asked in order. GitLab asks for a login even to say its version, in its own words, and
// so does a Gitea closed to visitors: a plain 401 is no sign of either, any server answers that.
var probes = []probe{
	{KindGitLab, "/api/v4/version", func(_ int, h http.Header, a probeAnswer) bool {
		return a.Version != "" || a.Message == "401 Unauthorized" || h.Get("X-Gitlab-Meta") != ""
	}},
	{KindGitea, "/api/v1/version", func(_ int, _ http.Header, a probeAnswer) bool {
		return a.Version != "" || strings.Contains(a.Message, "signed in user")
	}},
	{KindGitHub, "/api/v3/meta", func(_ int, h http.Header, _ probeAnswer) bool {
		return h.Get("X-GitHub-Enterprise-Version") != "" || h.Get("X-GitHub-Request-Id") != ""
	}},
}

// kindAt asks the server of svc what it is. It is "" for a server whose API motita does not speak.
func (s Store) kindAt(ctx context.Context, svc Service) Kind {
	ctx, cancel := context.WithTimeout(ctx, recognizeTimeout)
	defer cancel()
	client := API{HTTP: s.clientFor(ctx, svc)}.client()
	for _, p := range probes {
		// The host is a plain host name (see splitAddress), so the request always builds.
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, svc.protocol()+"://"+svc.Host+p.path, nil)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "motita")
		resp, err := client.Do(req)
		if err != nil {
			return "" // the next question would go to the same server
		}
		var a probeAnswer
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&a) // no JSON is an answer too
		_ = resp.Body.Close()
		if p.is(resp.StatusCode, resp.Header, a) {
			return p.kind
		}
	}
	return ""
}

// Recognize is the service to connect when the user gave a server without saying what it runs: the
// GitLab, Gitea or GitHub Enterprise it is, when its API takes the token, or else svc as it came. A
// password git accepts and the API refuses is a login for git alone.
func (s Store) Recognize(ctx context.Context, svc Service, token string) Service {
	if svc.HasAPI() || strings.TrimSpace(token) == "" {
		return svc
	}
	known, err := Custom(s.kindAt(ctx, svc), svc.Address(), s.Env)
	if err != nil {
		return svc
	}
	api := API{Service: known, HTTP: s.clientFor(ctx, known),
		Cred: oauth.Credential{AccessToken: strings.TrimSpace(token)}}
	if _, err := api.Whoami(ctx); err != nil {
		return svc
	}
	return known
}

// Resolve is ForRemote for a caller about to use the host's API. A host nobody connected in motita
// is recognised when this computer's git has a login for it, so that a private server git already
// works with needs no setting up.
func (s Store) Resolve(ctx context.Context, raw string) (Service, Remote, error) {
	svc, r, err := s.ForRemote(raw)
	if !errors.Is(err, ErrNoService) || svc.ID != "" || s.Machine == nil {
		return svc, r, err
	}
	plain, cerr := s.ForClone(raw)
	if cerr != nil || r.Path == "" {
		return svc, r, err
	}
	if _, lerr := s.Machine.Login(ctx, plain); lerr != nil {
		return svc, r, err
	}
	kind := s.Machine.kinds.get(plain.Address(), s.Machine.now(), func() (Kind, time.Duration) {
		if k := s.kindAt(ctx, plain); k != "" {
			return k, serverFresh
		}
		return "", machineFresh
	})
	known, cerr := Custom(kind, plain.Address(), s.Env)
	if cerr != nil {
		return svc, r, err
	}
	return known, r, nil
}

// ForClone is the service a login for a repository's address belongs to: the known one of its host,
// or else a plain git server at it.
func (s Store) ForClone(raw string) (Service, error) {
	host, insecure := remoteHost(raw)
	if svc, ok := s.at(host, insecure, isWeb(raw)); ok {
		return svc, nil
	}
	if insecure {
		host = "http://" + host
	}
	return Custom(KindGit, host, s.Env)
}

// serverFresh is how long what was learnt of a server is kept. A server that did not say what it is
// is asked again sooner (machineFresh): it may have been out of reach.
const serverFresh = time.Hour

// memory keeps answers by server address. It is safe for concurrent use.
type memory[T any] struct {
	mu   sync.Mutex
	kept map[string]keptAnswer[T]
}

type keptAnswer[T any] struct {
	until time.Time
	value T
}

// get is the kept answer for key, or else what ask says, kept for as long as it says from now on.
func (m *memory[T]) get(key string, now time.Time, ask func() (T, time.Duration)) T {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.kept[key]; ok && now.Before(k.until) {
		return k.value
	}
	v, fresh := ask()
	if m.kept == nil {
		m.kept = map[string]keptAnswer[T]{}
	}
	m.kept[key] = keptAnswer[T]{until: now.Add(fresh), value: v}
	return v
}

// clientFor is the transport of the requests to a host: the store's own, or else one that trusts the
// certificate authority this computer's git was told to trust for it. nil is the default one.
func (s Store) clientFor(ctx context.Context, svc Service) oauth.HTTPClient {
	if s.HTTP != nil || s.Machine == nil || svc.Insecure || !strings.Contains(svc.ID, "@") {
		return s.HTTP
	}
	return s.Machine.clients.get(svc.Host, s.Machine.now(), func() (oauth.HTTPClient, time.Duration) {
		return trustingClient(ctx, svc), serverFresh
	})
}

// trustingClient is a client that trusts the authority git was told to trust for a host besides the
// system's, or nil when it was told of none.
func trustingClient(ctx context.Context, svc Service) oauth.HTTPClient {
	file := os.Getenv("GIT_SSL_CAINFO")
	if file == "" {
		file = gitCAFile(ctx, svc)
	}
	pem, err := os.ReadFile(file) // #nosec G304 G703 -- the file the user's own git configuration names.
	if err != nil {
		return nil
	}
	pool, err := systemCerts()
	if err != nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM(pem)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	return &http.Client{Timeout: 30 * time.Second, Transport: tr}
}

// systemCerts is the authorities the system trusts; a variable so a test can take them away.
var systemCerts = x509.SystemCertPool

// gitCAFile is http.sslCAInfo of the user's and the system's configuration for a host, "" when unset.
func gitCAFile(ctx context.Context, svc Service) string {
	c, cancel := context.WithTimeout(ctx, machineTimeout)
	defer cancel()
	out, err := runMachine(c, append(MachineEnv(os.Environ()), "GIT_DIR="+noRepository), "",
		"git", "config", "--type=path", "--get-urlmatch", "http.sslCAInfo", "https://"+svc.Host)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
