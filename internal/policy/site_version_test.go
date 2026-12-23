package policy

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// Vercel builds the site when a commit reaches main, about ten minutes before that commit's release
// is published, so the version it stamps is always the previous one. The page then asks for the
// current one, and the releases API alone was not enough: it answers 60 anonymous requests per hour
// per address, and past that the page stayed one release behind. version.txt has no such limit:
// pages.yml writes it once the release is latest and Vercel proxies it from GitHub Pages.
func TestTheSiteReadsTheReleasedVersionFromVersionTxt(t *testing.T) {
	root := repoRoot(t)
	var cfg struct {
		Rewrites []struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
		} `json:"rewrites"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(root, "vercel.json"))), &cfg); err != nil {
		t.Fatalf("vercel.json: %v", err)
	}
	const want = "https://madkoding.github.io/motita/version.txt"
	if len(cfg.Rewrites) != 1 || cfg.Rewrites[0].Source != "/version.txt" || cfg.Rewrites[0].Destination != want {
		t.Errorf("vercel.json rewrites = %v, want /version.txt served from %s", cfg.Rewrites, want)
	}
	for file, text := range map[string]string{
		".github/workflows/pages.yml": "site/version.txt",
		".github/workflows/ci.yml":    "https://motita.kodingvibes.com/version.txt",
		"site/index.html":             `fetch("version.txt"`,
	} {
		if !strings.Contains(readFile(t, filepath.Join(root, file)), text) {
			t.Errorf("%s no longer mentions %s", file, text)
		}
	}
}

// pages.yml checks the site right before publishing it, which is after the merge and after the
// release: v5.33.0 merged with stale documentation pages and its site was never published. The same
// check has to run on the pull request.
func TestPullRequestsRunTheSiteCheckTheDeployRuns(t *testing.T) {
	const run = "run: ./scripts/verify-site.sh site"
	for _, file := range []string{".github/workflows/ci.yml", ".github/workflows/pages.yml"} {
		if !strings.Contains(readFile(t, filepath.Join(repoRoot(t), file)), run) {
			t.Errorf("%s does not have the step %q", file, run)
		}
	}
}
