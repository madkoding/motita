package policy

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"testing"
)

// Every installer embeds the release key on its own, next to ReleasePublicKey in the updater. One
// that lags behind refuses every release with "SHA256SUMS.sig does not verify against the release
// key": the v5.26.0 rotation left a stale install.sh online that did exactly that.
func TestEveryInstallerCarriesTheUpdatersReleaseKey(t *testing.T) {
	root := repoRoot(t)
	m := regexp.MustCompile(`(?m)^const ReleasePublicKey = "([^"]*)"$`).
		FindStringSubmatch(readFile(t, filepath.Join(root, "internal/updater/updater.go")))
	if m == nil {
		t.Fatal("internal/updater/updater.go no longer declares ReleasePublicKey; change this test with it")
	}
	want := m[1]

	shKey := regexp.MustCompile(`(?m)^RELEASE_PUBLIC_KEY="([^"]*)"$`)
	psKey := regexp.MustCompile(`(?m)^\$ReleasePublicKey = '([^']*)'$`)
	for file, re := range map[string]*regexp.Regexp{
		"scripts/install.sh":  shKey,
		"site/install.sh":     shKey,
		"scripts/install.ps1": psKey,
		"site/install.ps1":    psKey,
	} {
		got := re.FindStringSubmatch(readFile(t, filepath.Join(root, file)))
		if got == nil {
			t.Errorf("%s no longer embeds the release key in the form this test reads", file)
			continue
		}
		if got[1] != want {
			t.Errorf("%s embeds release key %q, the updater %q", file, got[1], want)
		}
	}
}

// The site's /install.sh and /install.ps1 redirect to the installers attached to releases/latest,
// so the installer a user runs always ships with the release it verifies. A copy served from the
// site's own build only refreshes when the site is redeployed, and went stale for a whole release.
func TestTheSiteInstallersRedirectToTheLatestRelease(t *testing.T) {
	var cfg struct {
		Redirects []struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
			Permanent   bool   `json:"permanent"`
		} `json:"redirects"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(repoRoot(t), "vercel.json"))), &cfg); err != nil {
		t.Fatalf("vercel.json: %v", err)
	}
	want := map[string]string{
		"/install.sh":  "https://github.com/madkoding/motita/releases/latest/download/install.sh",
		"/install.ps1": "https://github.com/madkoding/motita/releases/latest/download/install.ps1",
	}
	for _, r := range cfg.Redirects {
		if dest, ok := want[r.Source]; ok {
			if r.Destination != dest {
				t.Errorf("%s redirects to %s, want %s", r.Source, r.Destination, dest)
			}
			if r.Permanent {
				t.Errorf("%s redirects permanently; a cached 308 would outlive a change of host", r.Source)
			}
			delete(want, r.Source)
		}
	}
	for src := range want {
		t.Errorf("vercel.json does not redirect %s to the latest release", src)
	}
}

// The site deploys on its own from main and from nothing else: no deploy hook or secret to keep,
// and no PR previews, which burned the free plan's daily deploy limit. Safe since the installers
// redirect to the latest release: a deploy from main can no longer serve a stale release key.
func TestTheSiteDeploysFromMainOnly(t *testing.T) {
	var cfg struct {
		Git struct {
			DeploymentEnabled map[string]bool `json:"deploymentEnabled"`
		} `json:"git"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(repoRoot(t), "vercel.json"))), &cfg); err != nil {
		t.Fatalf("vercel.json: git.deploymentEnabled is not a branch map: %v", err)
	}
	want := map[string]bool{"**": false, "main": true}
	got := cfg.Git.DeploymentEnabled
	if len(got) != len(want) {
		t.Fatalf("git.deploymentEnabled = %v, want %v", got, want)
	}
	for branch, on := range want {
		if v, ok := got[branch]; !ok || v != on {
			t.Errorf("git.deploymentEnabled[%q] = %v, want %v", branch, v, on)
		}
	}
}
