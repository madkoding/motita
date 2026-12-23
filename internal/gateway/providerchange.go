package gateway

import (
	"cmp"
	"net/http"
	"net/url"
	"strings"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/onboard"
)

// THE ONE DOOR A PROVIDER'S KEY AND ADDRESS ARE CHANGED THROUGH.
//
// Settings → Providers and Settings → Inference both write them. What they must never do is the
// same: send a key in the clear, send one to an address it was not given for, or save one the
// environment or the configuration file overrides, which would look saved and not be the one used.

// noKey is the token sent to a server that takes none: the OpenAI protocol always carries one. It is
// no secret, so it may go anywhere.
const noKey = "none"

// providerChange is what a request changes of a provider; a nil field stays as it is. An empty base is
// the provider's default one.
type providerChange struct {
	key, base *string
}

// denial is why a change is refused, with a code the page can tell apart when it has one.
type denial struct {
	status    int
	code, msg string
}

func (d *denial) write(w http.ResponseWriter) {
	if d.code == "" {
		writeError(w, d.status, d.msg)
		return
	}
	writeRefusal(w, d.status, d.code, d.msg)
}

var (
	errKeyForNewAddress = &denial{http.StatusBadRequest, "key_for_new_address", "type the key again for the new " +
		"address (or \"none\" when it takes none): the saved one is only sent where it was saved for"}
	errClearText = &denial{http.StatusBadRequest, "cleartext", "plain http to a host outside your network would send " +
		"the key in the clear: use https"}
	errEnvKey = &denial{http.StatusConflict, "env_key", "the key comes from an environment variable, which wins over " +
		"one saved here and would be sent to the address: unset it on the gateway's machine to manage the key and the " +
		"address from the settings"}
	errConfigKey = &denial{http.StatusConflict, "config_key", "the key is written in the configuration file " +
		"(llm.api_key), which wins over one saved here: remove it from there to manage the key from the settings"}
	errSpeechKey = &denial{http.StatusConflict, "env_key", "the key comes from an environment variable or the " +
		"configuration file, which win over one saved here, and would be sent to the new address: remove it from there first"}
)

// sameServer says two addresses are the same scheme, host and port: a key given for one is the other's.
func sameServer(a, b string) bool {
	x, errX := url.Parse(strings.TrimSpace(a))
	y, errY := url.Parse(strings.TrimSpace(b))
	return errX == nil && errY == nil && x.Scheme == y.Scheme && strings.EqualFold(x.Host, y.Host)
}

// keyMoves says a saved key would be sent to a server it was not saved for. An empty address is none:
// the key was waiting for one.
func keyMoves(key, from, to string) bool {
	return key != "" && key != noKey && from != "" && !sameServer(from, to)
}

// denyVoice is why a change of a speech service is refused, or nil: key is the one its block has now,
// from and to its address before and after, typed whether the request brings a key of its own. A key
// that is not the saved one comes from outside the credentials file, so it stays whatever is typed.
func denyVoice(key, saved, from, to string, typed bool) *denial {
	switch {
	case !keyMoves(key, from, to):
		return nil
	case key != saved:
		return errSpeechKey
	case typed:
		return nil
	default:
		return errKeyForNewAddress
	}
}

// denyKey is why a key cannot be saved for a provider, or nil.
func (s *Server) denyKey(cfg config.LLM, p onboard.Provider, key string) *denial {
	if why := checkKey(p, key); why != "" {
		return &denial{status: http.StatusBadRequest, msg: why}
	}
	switch config.KeySource(s.opts.ConfigPath, cfg, p.ID) {
	case config.KeyEnv:
		return errEnvKey
	case config.KeyConfig:
		return errConfigKey
	default:
		return nil // saved here, or not at all: the new one takes its place
	}
}

// denyChange is why a change of a provider is refused, or nil.
func (s *Server) denyChange(cfg config.LLM, p onboard.Provider, ch providerChange) *denial {
	from := effectiveBase(cfg, p.ID)
	to := from
	if ch.base != nil {
		to = cmp.Or(*ch.base, p.DefaultBaseURL)
	}
	key := config.KeyForEndpoint(p.ID, to, ownKey(cfg, p.ID))
	switch {
	case ch.key != nil:
		key = *ch.key
		if d := s.denyKey(cfg, p, key); d != nil {
			return d
		}
	case to == p.DefaultBaseURL || !keyMoves(key, from, to):
		// The provider's own address, or the one the key was saved for.
	case config.KeySource(s.opts.ConfigPath, cfg, p.ID) == config.KeyEnv:
		return errEnvKey
	default:
		return errKeyForNewAddress
	}
	if key != "" && key != noKey && config.IsClearTextToRemote(to) {
		return errClearText
	}
	return nil
}

// changeProvider checks a change, saves it and hands it to the open conversations. It answers the
// request itself, and returns false, when it could not.
func (s *Server) changeProvider(w http.ResponseWriter, cfg config.LLM, p onboard.Provider, ch providerChange) bool {
	if ch.key != nil {
		key := strings.TrimSpace(*ch.key)
		ch.key = &key
	}
	if d := s.denyChange(cfg, p, ch); d != nil {
		d.write(w)
		return false
	}
	if err := s.saveProvider(cfg, p, ch); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return false
	}
	s.refreshSessions(p.ID)
	return true
}
