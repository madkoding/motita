package gitx

import (
	"context"
	"strings"
)

// ListedFiles are the files under dir that the repository holds or would add: every tracked file
// and every untracked one git does not ignore, relative to dir and with forward slashes.
func ListedFiles(ctx context.Context, dir string) (map[string]bool, error) {
	raw, err := executeRaw(ctx, dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, describe("could not list the repository's files", string(raw), err)
	}
	listed := map[string]bool{}
	for _, f := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		listed[f] = true
	}
	return listed, nil
}
