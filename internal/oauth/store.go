package oauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Credential is what a direct login leaves behind for one provider: the token
// the LLM client sends, the token that renews it, and the few facts some
// providers need on every request (the ChatGPT account, the Qwen resource host,
// the Google quota project).
//
// It is stored as JSON with 0600 permissions, one file per provider, and never
// in the configuration: the configuration is meant to be shareable, and a
// credential that renews itself cannot live in a file the user sources once.
type Credential struct {
	Provider     string    `json:"provider"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	// AccountID is the ChatGPT account the Codex backend bills (chatgpt-account-id).
	AccountID string `json:"account_id,omitempty"`
	// BaseURL is the API host the login itself named: Copilot's plan endpoint,
	// Qwen's resource_url. Empty means the provider's default.
	BaseURL string `json:"base_url,omitempty"`
	// ProjectID is the Google Cloud project billed for Gemini (x-goog-user-project).
	ProjectID string `json:"project_id,omitempty"`
	// ClientID and ClientSecret are kept for providers whose refresh needs the
	// client that issued the token (Google: the user's own OAuth client).
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	// Username is the account a git host login belongs to: the name a credential
	// helper answers with, and what the settings screen shows as "connected as".
	Username string `json:"username,omitempty"`
	// Basic marks a token that is really a password (a Bitbucket app password) and
	// is therefore sent with HTTP Basic and the Username, not as a Bearer token.
	Basic bool `json:"basic,omitempty"`
	// UpdatedAt is when the file was last written, for the status line.
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// expirySkew is how early a token is treated as expired, so a request is never
// sent with a token that dies on the way.
const expirySkew = 2 * time.Minute

// NeedsRefresh reports whether the access token is missing or about to expire.
// A token with no expiry is used until the server refuses it.
func (c Credential) NeedsRefresh(now time.Time) bool {
	if c.AccessToken == "" {
		return true
	}
	if c.ExpiresAt.IsZero() {
		return false
	}
	return now.Add(expirySkew).After(c.ExpiresAt)
}

// ErrNoCredential means no login was stored for the provider.
var ErrNoCredential = errors.New("no stored login for this provider")

// CredentialPath is where a provider's credential lives inside dir.
func CredentialPath(dir, provider string) string {
	return filepath.Join(dir, strings.ToLower(strings.TrimSpace(provider))+".json")
}

// providerName is what a provider may be called on disk: a file name, never a path.
var providerName = regexp.MustCompile(`^[a-z0-9][a-z0-9@._-]*$`)

// credentialFile is CredentialPath for reading and writing: a provider whose name is not a
// plain file name (a separator, a "..") is refused instead of naming a file outside dir.
func credentialFile(dir, provider string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(provider))
	if !providerName.MatchString(name) || strings.Contains(name, "..") {
		return "", fmt.Errorf("%q is not a valid provider name", provider)
	}
	return filepath.Join(dir, name+".json"), nil
}

// HasCredential reports whether a usable credential is stored for provider.
func HasCredential(dir, provider string) bool {
	c, err := LoadCredential(dir, provider)
	return err == nil && (c.AccessToken != "" || c.RefreshToken != "")
}

// LoadCredential reads the stored credential of a provider.
func LoadCredential(dir, provider string) (Credential, error) {
	if dir == "" {
		return Credential{}, ErrNoCredential
	}
	file, err := credentialFile(dir, provider)
	if err != nil {
		return Credential{}, err
	}
	data, err := os.ReadFile(file) // #nosec G304 -- motita's own credential file, in a 0700 folder.
	if errors.Is(err, fs.ErrNotExist) {
		return Credential{}, ErrNoCredential
	}
	if err != nil {
		return Credential{}, err
	}
	var c Credential
	if err := json.Unmarshal(data, &c); err != nil {
		return Credential{}, fmt.Errorf("the stored login for %s is unreadable: %w", provider, err)
	}
	if c.Provider == "" {
		c.Provider = provider
	}
	return c, nil
}

// SaveCredential writes a credential atomically with 0600 permissions, in a
// 0700 directory: it is a secret, and a half-written file would be a login lost.
func SaveCredential(dir string, c Credential) error {
	if dir == "" {
		return errors.New("there is no directory to store the login in")
	}
	if c.Provider == "" {
		return errors.New("a credential must name its provider")
	}
	file, err := credentialFile(dir, c.Provider)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	c.UpdatedAt = time.Now().UTC()
	// #nosec G117 -- the credential is meant to be stored: written 0600 in a 0700 folder just below.
	data, _ := json.MarshalIndent(c, "", "  ") // a struct of strings and times always encodes
	// The temporary name carries the pid, so two processes renewing at once do not
	// write into each other's file before the rename.
	tmp := filepath.Join(dir, fmt.Sprintf(".%s-%d.tmp", strings.TrimSuffix(filepath.Base(file), ".json"), os.Getpid()))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("could not write the login: %w", err)
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("could not store the login: %w", err)
	}
	return nil
}

// DeleteCredential removes a stored login. A missing file is not an error.
func DeleteCredential(dir, provider string) error {
	file, err := credentialFile(dir, provider)
	if err != nil {
		return err
	}
	err = os.Remove(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
