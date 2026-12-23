package config

import (
	"os"
	"path/filepath"
	"strings"
)

// CredentialsPath is the file the first-run wizard keeps the key in: beside the configuration,
// with the same base name and the .env extension (~/.motita/motita.env next to
// ~/.motita/motita.yaml).
//
// It is exported because two packages have to agree on it: the wizard writes it and the loader
// reads it. A second derivation of the name is how the key ended up written to one file and looked
// for in none.
func CredentialsPath(configPath string) string {
	return strings.TrimSuffix(configPath, filepath.Ext(configPath)) + ".env"
}

// credentialKey is the key the credentials file beside a configuration holds for its provider,
// or "" when there is no file or no key in it.
//
// This is what makes the wizard's promise true. It used to write the key to motita.env and then
// tell the user to `source` the file - and the very next thing it did, on a first run, was start
// the interface in the same process, where nothing had been sourced: the first screen a new user
// saw after pasting their key was "the LLM key is missing". The file is now read the way the YAML
// is, as the value the environment overrides, so an exported variable still wins over it.
//
// The provider's own variable comes first, then the generic MOTITA_LLM_API_KEY, which belongs to
// whichever provider the configuration names - the same precedence the environment has.
func credentialKey(configPath, provider string) string {
	creds := readCredentials(CredentialsPath(configPath))
	if v := creds[ProviderKeyVariable(provider)]; v != "" {
		return v
	}
	// The variable a key saved from the browser goes under (OPENAI_API_KEY for the OpenAI pair).
	if v := creds[ProviderStoreVariable(provider)]; v != "" {
		return v
	}
	if legacy := legacyKeyVariable(provider); legacy != "" {
		if v := creds[legacy]; v != "" {
			return v
		}
	}
	return creds[genericKeyVariable]
}

// homeCredentialKey is the key the motita home's credentials file holds under a provider's OWN
// variable, for a switch to that provider. The generic variable is deliberately not consulted,
// for the reason ProviderKeyFromEnv gives: it belongs to the configured provider, and handing it
// to another one sends one vendor's key to another vendor.
//
// The OpenAI pair is read under OPENAI_API_KEY, the variable a key saved from the browser goes
// under; the gateway's own credentials file is read before the home's (see UseCredentialsBeside).
func homeCredentialKey(provider string) string {
	name := ProviderStoreVariable(provider)
	if name == "" {
		return ""
	}
	return storedValue(name)
}

// readCredentials parses the file the wizard writes: comments, blank lines and
// `export NAME='value'` lines. A missing or unreadable file is an empty map - having no stored key
// is the ordinary case, not an error.
//
// It is NOT a shell. The file is meant to be sourced by one, so it accepts what the wizard writes
// and the obvious hand edits of it (no `export`, double quotes, a bare value), and nothing is ever
// executed or expanded.
func readCredentials(path string) map[string]string {
	data, err := os.ReadFile(path) // #nosec G304 -- motita's own credentials file under its configuration folder.
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out[name] = strings.TrimSpace(unquoteShell(strings.TrimSpace(value)))
	}
	return out
}

// unquoteShell reads one shell word the way a POSIX shell would for the quoting the wizard
// produces: single-quoted runs are literal, double-quoted runs honour \" and \\, and a
// backslash outside quotes escapes the next character - so the wizard's quoting of a key with an
// apostrophe in it reads back as the key it wrote.
func unquoteShell(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'':
			i = unquoteSingle(&b, s, i)
		case '"':
			i = unquoteDouble(&b, s, i)
		case '\\':
			i = unquoteEscape(&b, s, i)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// unquoteSingle copies the single-quoted run that opens at s[i], literally, and returns the index
// of its closing quote. An unterminated run takes the rest of s.
func unquoteSingle(b *strings.Builder, s string, i int) int {
	j := strings.IndexByte(s[i+1:], '\'')
	if j < 0 {
		b.WriteString(s[i+1:])
		return len(s)
	}
	b.WriteString(s[i+1 : i+1+j])
	return i + j + 1
}

// unquoteDouble copies the double-quoted run that opens at s[i], honouring \" and \\, and returns
// the index of its closing quote (len(s) when it is unterminated).
func unquoteDouble(b *strings.Builder, s string, i int) int {
	i++
	for ; i < len(s) && s[i] != '"'; i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
			i++
		}
		b.WriteByte(s[i])
	}
	return i
}

// unquoteEscape copies the character a backslash at s[i] escapes, and returns its index. A
// trailing backslash escapes nothing and is dropped.
func unquoteEscape(b *strings.Builder, s string, i int) int {
	if i+1 < len(s) {
		i++
		b.WriteByte(s[i])
	}
	return i
}

// SecretFiles are the files and directories of motita's that hold secrets, for the sandbox to
// keep from the commands it confines: the logins, and the configuration with the key file beside
// it, both the motita home's and, when another one was loaded, that one. A configuration can hold
// llm.api_key and the gateway's tokens, so it counts as one. Added to them are the gateway's own
// state under the motita home - its bearer token, the web-push VAPID private key under push/, and
// the persisted sessions - which a confined command has no reason to read and could use to forge
// an approved request or recover a conversation. A path that cannot be made absolute comes back
// empty and is ignored by the sandbox; a path under a directory the command writes is dropped by
// the sandbox too, so naming one that does not apply is harmless.
func SecretFiles(loaded string) []string {
	files := []string{AuthDir(), File(), CredentialsPath(File()), SecretsPath(File())}
	if loaded != "" {
		abs, _ := filepath.Abs(loaded)
		files = append(files, abs, CredentialsPath(abs), SecretsPath(abs))
	}
	if dir := Dir(); dir != "" {
		files = append(files,
			filepath.Join(dir, "gateway.token"),
			filepath.Join(dir, "push"),
			filepath.Join(dir, "sessions"),
			filepath.Join(dir, "approvals.json"))
	}
	return files
}

// StoredCredentials is every variable the credentials file beside a configuration holds, for the
// wizard: a user who runs it again to change the model should not have to paste their key again,
// and the wizard can only offer to keep a key it can see.
func StoredCredentials(configPath string) map[string]string {
	return readCredentials(CredentialsPath(configPath))
}
