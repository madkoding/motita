package gateway

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

const cspHeader = "Content-Security-Policy"

// directly asks the other computer itself, with its own token.
func directly(t *testing.T, there *Server, method, path, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, there.BaseURL()+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+otherToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// TestTheProxyIsNeverMorePermissiveThanTheRoute is the contract of the proxy with every route that
// serves content somebody else wrote: whatever confines it when it is opened on its own computer
// confines it here too, where it is shown under this gateway's origin.
func TestTheProxyIsNeverMorePermissiveThanTheRoute(t *testing.T) {
	here := newTestServer(t, &fakeService{})
	there := newTestServer(t, &fakeService{}, func(o *Options) {
		o.Token, o.SessionDir, o.ArtifactDir = otherToken, t.TempDir(), t.TempDir()
		o.NewService = func() (Service, error) { return &fakeService{}, nil }
	})
	c, err := there.createSession()
	if err != nil {
		t.Fatal(err)
	}
	c.workspace = t.TempDir()
	id, base := connect(t, here, there), "/v1/sessions/"+c.id
	for _, name := range []string{"page.html", "drawing.svg", "code.js", "notes.txt"} {
		if res := directly(t, there, http.MethodPut, base+"/artifacts/"+name, "<b>x</b>"); res.StatusCode != 204 {
			t.Fatalf("put %s: %d", name, res.StatusCode)
		}
	}
	for _, name := range []string{"shot.png", "sheet.html"} {
		if res := directly(t, there, http.MethodPost, base+"/attachments?name="+name, "x"); res.StatusCode >= 300 {
			t.Fatalf("attach %s: %d", name, res.StatusCode)
		}
	}
	for _, path := range []string{
		base + "/artifacts/page.html", base + "/artifacts/page.html?download=1", base + "/artifacts/drawing.svg",
		base + "/artifacts/code.js", base + "/artifacts/notes.txt",
		base + "/attachments/shot.png", base + "/attachments/sheet.html",
		base + "/artifacts", base + "/messages", "/v1/sessions", base + "/artifacts/missing.html",
	} {
		direct, there := directly(t, there, http.MethodGet, path, ""), proxied(t, here, http.MethodGet, id, path, "")
		if there.StatusCode != direct.StatusCode {
			t.Fatalf("%s: %d proxied, %d direct", path, there.StatusCode, direct.StatusCode)
		}
		for _, h := range []string{"Content-Type", "Content-Disposition", "X-Content-Type-Options", "Referrer-Policy"} {
			if want, got := direct.Header.Values(h), there.Header.Values(h); !slices.Equal(got, want) {
				t.Errorf("%s: %s = %q proxied, %q direct", path, h, got, want)
			}
		}
		// A browser enforces every policy sent, so keeping the direct one whole is enough.
		got := strings.Join(there.Header.Values(cspHeader), "\n")
		if !strings.Contains(got, direct.Header.Get(cspHeader)) || !strings.Contains(got, "sandbox") {
			t.Errorf("%s: policy %q proxied, %q direct", path, got, direct.Header.Get(cspHeader))
		}
	}
}

func TestTheProxySandboxesWhatTheOtherComputerDoesNot(t *testing.T) {
	for name, theirs := range map[string][]string{
		"none":     nil,
		"a page's": {pageCSP},
		"loose":    {"default-src *", "sandbox allow-scripts allow-same-origin"},
	} {
		ours, res := http.Header{}, http.Header{cspHeader: theirs}
		ours.Set(cspHeader, pageCSP)
		isolateProxied(ours, res)
		if p := ours.Get(cspHeader); !strings.Contains(p, "sandbox") || strings.Contains(p, "allow-scripts") {
			t.Errorf("%s: this gateway's own policy = %q", name, p)
		}
	}
}
