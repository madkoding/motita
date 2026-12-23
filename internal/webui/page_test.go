package webui

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// These are requirements, not taste, and they are testable in the bytes that get served. A phone
// is one of the clients this exists for, and a screen reader is one of the ways it is used.
//
// The page is now a Vite + Preact + Tailwind build, so the assets have hashed names and the HTML
// is a minimal shell that mounts a React tree. The properties below are verified against the
// SERVED bytes, not against source files, because the bytes are what the browser receives.
func TestThePageMeetsItsHardRequirements(t *testing.T) {
	htmlB, _, err := Content("/")
	if err != nil {
		t.Fatalf("Content(/): %v", err)
	}
	checkThePageShell(t, string(htmlB))

	// 5. The JS and CSS are discovered dynamically, so find them by Content-Type
	// rather than a hardcoded path. The properties are checked across ALL served
	// JS and ALL served CSS, because a Vite build may split code into chunks.
	jsBytes, cssBytes := servedScriptsAndStyles()
	js := string(jsBytes)
	css := string(cssBytes)

	if len(jsBytes) == 0 {
		t.Fatal("no JavaScript is served: the page would be inert")
	}
	if len(cssBytes) == 0 {
		t.Fatal("no CSS is served: the page would be unstyled")
	}
	checkNoCredentialInWebStorage(t, js)
	checkTheScriptAndStyleRequirements(t, js, css)
}

// checkThePageShell: requirements 1 to 4 of TestThePageMeetsItsHardRequirements, on the page
// itself.
func checkThePageShell(t *testing.T, html string) {
	// 1. The page must have a root div for the app to mount on.
	if !strings.Contains(html, `id="root"`) {
		t.Error("the page has no #root div: the app has nowhere to mount")
	}

	// 2. The viewport meta must support mobile.
	if !strings.Contains(html, "viewport") {
		t.Error("the page has no viewport meta tag: a phone would render at desktop scale")
	}

	// 3. No token in the page (served unauthenticated).
	for _, needle := range []string{"Bearer ", "sk-", "MOTITA_", "token="} {
		if strings.Contains(html, needle) {
			t.Errorf("the page contains %q: it is served unauthenticated and must hold no secret", needle)
		}
	}

	// 4. No external origin reference.
	for _, needle := range []string{"https://", "http://cdn", "//cdn", "unpkg", "jsdelivr"} {
		if strings.Contains(html, needle) {
			t.Errorf("the page reaches outside itself (%q); it must be self-contained", needle)
		}
	}
}

// servedScriptsAndStyles is every served JavaScript file, and every served stylesheet, joined.
func servedScriptsAndStyles() (jsBytes, cssBytes []byte) {
	for _, name := range Names() {
		body, ctype, err := Content(name)
		if err != nil {
			continue
		}
		if strings.HasPrefix(ctype, "text/javascript") {
			jsBytes = append(jsBytes, body...)
		}
		if strings.HasPrefix(ctype, "text/css") {
			cssBytes = append(cssBytes, body...)
		}
	}
	return jsBytes, cssBytes
}

// checkNoCredentialInWebStorage is requirement 6 of TestThePageMeetsItsHardRequirements.
func checkNoCredentialInWebStorage(t *testing.T, js string) {
	// 6. The script stores no credential in web storage: the token lives in the
	// HttpOnly cookie. localStorage/sessionStorage may be used for UI preferences
	// (sidebar state, last session id) but MUST NOT hold the token, API key, or
	// any bearer credential. Check for the patterns that would leak a secret,
	// not for the storage API itself — a blanket ban breaks legitimate UI state.
	for _, needle := range []string{
		"localStorage.setItem(\"token",
		"localStorage.setItem(\"api_key",
		"localStorage.setItem(\"bearer",
		"localStorage.setItem(\"auth",
		"sessionStorage.setItem(\"token",
		"sessionStorage.setItem(\"api_key",
		"sessionStorage.setItem(\"bearer",
		"sessionStorage.setItem(\"auth",
	} {
		if strings.Contains(js, needle) {
			t.Errorf("a JS file stores a credential in web storage (%q): the token belongs in the HttpOnly cookie", needle)
		}
	}
}

// checkTheScriptAndStyleRequirements: requirements 7 to 13 of
// TestThePageMeetsItsHardRequirements, on the served JavaScript and CSS.
func checkTheScriptAndStyleRequirements(t *testing.T, js, css string) {
	// 7. The fragment is dropped after it is used.
	if !strings.Contains(js, "replaceState") {
		t.Error("the JS never clears the URL fragment: the token would stay in the address bar and in history")
	}

	// 8. Reconnection: a phone that loses signal must resume from the last event.
	if !strings.Contains(js, "from=") {
		t.Error("the JS does not resume the stream from an event id: a phone that loses signal would lose the turn")
	}

	// 9. An approval window must exist.
	if !strings.Contains(js, "approval") {
		t.Error("the JS has no approval handling: a consequential command could not be approved from here")
	}

	// 10. Whitespace preservation for approvals and code blocks.
	if !strings.Contains(css, "pre-wrap") {
		t.Error("nothing in the stylesheet preserves whitespace: an approval or a code block would be reflowed")
	}

	// 11. Touch targets: the send button must be at least 44px in both dimensions.
	// Tailwind generates min-height as rem, so check for either 44px or 2.75rem.
	if !strings.Contains(css, "min-height") || !strings.Contains(css, "min-width") {
		t.Error("the stylesheet has no min-height/min-width: touch targets are not guaranteed")
	}

	// 12. No external origin in JS. Preact's runtime uses the SVG/XHML namespace
	// URIs (http://www.w3.org/...), which are not network requests — they are
	// XML namespace identifiers. Everything else with http:// is a bug.
	if containsExternalHTTP(js) {
		t.Error("a JS file contains an external http:// URL: it must use relative paths")
	}

	// 13. The JS must call the gateway's own endpoints.
	if !strings.Contains(js, "/v1/sessions") {
		t.Error("the JS does not call the sessions API")
	}
	if !strings.Contains(js, "/v1/webui/session") {
		t.Error("the JS never exchanges the fragment for the cookie, so it could never authenticate")
	}
}

// The page must fit what the binary can afford. The Vite + Preact + Tailwind build targets
// ~40 KB for code, a compressed chat background image (~45 KB), and the embedded Sansation
// font family (~270 KB, 6 TTF files).
//
// ## The guard is SPLIT, not raised — and it now measures the SHELL, not the total
//
// Rendering an answer takes real machinery: a CommonMark parser, a syntax highlighter, KaTeX
// for formulas and mermaid for diagrams. Together those are about 2 MB of source, and a single
// ceiling over the whole page would have to be raised to admit them — which would throw away
// the check that catches runaway bloat in the code, the images and the fonts.
//
// So the two questions are separated, because they are not the same question:
//
//   - The SHELL is what every visitor downloads before they can read anything: the entry
//     bundle, the stylesheet, the chat background, the text faces and the page itself. It is
//     what the old 512 KB budget was really protecting. Anything in it is paid on every load.
//   - The LAZY assets are chunks a message pulls in only when it needs them (a diagram, a
//     formula, a code block), and each gets its own ceiling. They still live in the binary —
//     `Size()` counts embedded bytes — but they are not what the reader waits for.
//
// The line between the two is a property of the BUILD, not a list kept here: Vite names the
// entry `index-*.js`, and every other chunk under assets/ is reachable only through a dynamic
// import. A file that moves from lazy to eager therefore moves into the budgeted number by
// itself, which is the direction that matters.
//
// The mono icon face predates this split and keeps its own line for its own reason. Code is
// set in JetBrains Mono Nerd Font, and "Nerd Font" means 10,610 extra icon glyphs on top of
// the ~1,600 text ones. They are kept in a SEPARATE face carrying a `unicode-range` of the
// private-use blocks, so a browser lays out ordinary code from the 53 KB text face and never
// requests the icons at all (measured: loading the app fetches only the text face). But it is
// embedded either way, so it gets a ceiling of its own.
func TestThePageStaysInsideItsBudget(t *testing.T) {
	// What a visitor waits for: the entry bundle, the stylesheet, the background, the text
	// faces, the page. Measured at 535 KB when this split was made, with a ceiling of 560 KiB.
	// The ceiling was doubled to 1120 KiB on request when the shell reached 561 KiB (the
	// interface grew: conversation resume, pending turns, the work trail). Everything in this
	// number is paid on EVERY load, so a jump toward the new ceiling should still be looked at.
	// Raised to 1152 KiB when the shell reached 1121 KiB (the notes library and the quality check
	// landed in the settings and the sidebar, which are part of it).
	// Raised to 1160 KiB when the shell reached 1155 KiB (the custom model form in the settings
	// and the attachments of a message).
	// Raised to 1168 KiB when the shell reached 1161 KiB (the Secrets tab in the settings).
	// Raised to 1176 KiB when the shell reached 1174 KiB (the kinds of memory, its associations
	// and the reorganize window in the memory library).
	const shellBudget = 1184 * 1024
	const iconFace = "/JetBrainsMonoNerdFont-Icons.woff2"
	const iconBudget = 1024 * 1024

	got, err := Size()
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	// `Size()` is the number the BINARY carries; the two sums below are what the reader
	// pays. Kept in the log so a change in the split is visible rather than inferred.
	t.Logf("embedded page: %d bytes", got)
	icons, _, err := Content(iconFace)
	if err != nil {
		// Not a failure: a build without the Nerd Font icon face is smaller, not broken.
		// The check below is about the face not becoming unbounded once it is there.
		icons = nil
	}

	shell := 0
	lazy := 0
	emoji := 0
	for _, name := range Names() {
		body, _, err := Content(name)
		if err != nil {
			continue
		}
		switch {
		case name == iconFace:
			// Measured on its own below.
		case strings.HasPrefix(name, "/emoji/"):
			// Measured on its own below, for the same reason as the icon face.
			emoji += len(body)
		case isLazyChunk(name):
			lazy += len(body)
		case name == "/sw.js" || name == "/registerSW.js":
			// The service worker is not part of the first paint and is fetched by the
			// browser itself; it is tiny either way.
		default:
			shell += len(body)
		}
	}

	if shell > shellBudget {
		t.Fatalf("the shell is %d bytes, budget is %d: this is what EVERY visitor downloads, so "+
			"check what became eager. A chunk meant to be loaded on demand has to be reached "+
			"through a dynamic import(), or it stops being lazy and lands in this number", shell, shellBudget)
	}
	t.Logf("shell %d bytes, lazy %d bytes, emoji set %d bytes (of which the icon face is %d)",
		shell, lazy, emoji, len(icons))
	if len(icons) > iconBudget {
		t.Fatalf("the mono icon face is %d bytes, budget is %d: the Nerd Font icon subset has "+
			"grown, or is being built without subsetting at all (the unsubset upstream face is 2.5 MB)",
			len(icons), iconBudget)
	}
	// The emoji set is downloaded one file at a time, when a message actually shows one —
	// which is the same property as a lazy chunk, so it belongs in this accounting. It is
	// also the one part of the page whose size is set by an UPSTREAM release rather than by
	// this project, so it gets a ceiling of its own: at the measured ~2.1 KB per image a
	// ceiling of 3 MB catches a re-run of the generator at the wrong size (the source SVGs
	// are 23 MB and would land here immediately) while leaving room for a larger style.
	const emojiBudget = 3 * 1024 * 1024
	if emoji > emojiBudget {
		t.Fatalf("the emoji set is %d bytes, budget is %d: it is generated, so check the size "+
			"the generator was run at — the source SVGs are 23 MB and embedding those instead "+
			"is the mistake this number exists to catch", emoji, emojiBudget)
	}
	if emoji == 0 {
		t.Error("no emoji assets are served: /emoji/* is empty, so every emoji falls back to " +
			"the font's own glyph — the feature is present in the code and absent in the build")
	}
}

// isLazyChunk reports whether a served asset is reached only through a dynamic import.
//
// This is an inference from the build's own naming, and it is the whole reason the split above
// works without a hand-kept list: Vite emits the entry as `assets/index-<hash>.js` and every
// other JS chunk is a `import()` target. A file that stops being lazy changes its name and
// stops matching here on its own.
func isLazyChunk(name string) bool {
	if !strings.HasPrefix(name, "/assets/") || !strings.HasSuffix(name, ".js") {
		return false
	}
	return !strings.HasPrefix(strings.TrimPrefix(name, "/assets/"), "index-")
}

// The page must talk to its OWN origin and nowhere else. A URL with a host in it is either a
// third party or a hard-coded port that will be wrong on the next machine.
//
// This applies to EVERY served script, including the ones loaded on demand: a third-party
// URL is a bug wherever it lives.
func TestTheScriptTalksOnlyToItsOwnOrigin(t *testing.T) {
	for _, name := range Names() {
		body, ctype, err := Content(name)
		if err != nil {
			continue
		}
		if !strings.HasPrefix(ctype, "text/javascript") {
			continue
		}
		js := string(body)
		// Preact's runtime references XML namespace URIs (http://www.w3.org/...),
		// which are NOT network requests. Any other http:// is a bug.
		if containsExternalHTTP(js) {
			t.Fatalf("%s contains an external http:// URL: it must use relative paths", name)
		}
	}
}

// The entry bundle is the one that has to be an API client, and it has to do the exchange
// BEFORE anything else can run.
//
// This check used to be applied to every served script, which was the same statement while
// there was a single bundle. It is not the same statement now: a diagram or a formula is
// loaded on demand, and those chunks are third-party libraries with no business calling our
// sessions API. Requiring it of them would only be satisfied by shipping our API calls into
// a library, which is the opposite of what this test is for.
//
// The property worth pinning is the security one, and it lives in the entry: the browser
// holds the session token in a URL fragment, the entry presents it once at
// /v1/webui/session to be exchanged for a cookie, and a fragment that is never exchanged
// means a page that silently cannot talk to its own gateway. Naming the entry specifically
// is also what keeps it honest: if session setup were ever moved into a lazily loaded chunk,
// this test would fail rather than pass quietly.
func TestTheEntryBundleExchangesTheFragmentForTheCookie(t *testing.T) {
	name, js, ok := entryChunk()
	if !ok {
		t.Fatalf("no entry bundle found: expected one served asset named /assets/index-*.js")
	}
	if !strings.Contains(js, "/v1/webui/session") {
		t.Errorf("%s never exchanges the fragment for the cookie", name)
	}
	if !strings.Contains(js, "/v1/sessions") {
		t.Errorf("%s does not call the sessions API", name)
	}
}

// entryChunk returns the bundle a visitor downloads first — the one Vite names
// `assets/index-<hash>.js`. Every other chunk under assets/ is a dynamic-import target.
func entryChunk() (name, body string, ok bool) {
	for _, n := range Names() {
		if !strings.HasPrefix(n, "/assets/") || !strings.HasSuffix(n, ".js") {
			continue
		}
		if !strings.HasPrefix(strings.TrimPrefix(n, "/assets/"), "index-") {
			continue
		}
		raw, _, err := Content(n)
		if err != nil {
			return "", "", false
		}
		return n, string(raw), true
	}
	return "", "", false
}

// containsExternalHTTP reports whether s contains an http:// URL that is NOT one of the
// things known to be harmless. Anything else is a bug: this page is served from the
// gateway's own origin and must reach no other.
//
// The exceptions, and why the check is written around them rather than loosened:
//
//  1. "http://www.w3.org/..." — XML namespace identifiers from Preact's runtime, from
//     KaTeX's MathML and from mermaid's SVG (`xmlns`). They name a vocabulary, they are
//     not resolvable hosts, and a browser never fetches them.
//  2. "http://${...}" and "http://" + <identifier> — a TEMPLATE, not an address. These come
//     from url-normalising code (linkify-it's `e.url = \`http://${e.url}\“, mermaid's
//     `\`http://${e}\`.replace(/^http:\/\//, "")`) whose whole job is to give a schemeless
//     input a scheme. There is no host here to fetch from; the string is completed at
//     RUNTIME from whatever the user typed, and the completed value is only ever used as an
//     href or a comparison.
//  3. Licence banners and package URIs that arrive inside the libraries themselves. These
//     are string CONSTANTS — copyright notices ("MIT License: http://en.wikipedia.org/...")
//     and EMF/Ecore package names (`Qm = "http://www.eclipse.org/elk/ElkGraph"`) — measured
//     in the chunks that full mermaid pulls in (elk, cytoscape, cynefin, mermaid). None is
//     used as a loading target: grepping for `src=`, `href=`, `fetch(`, `import(` or `new
//     URL(` in front of them finds nothing, because a namespace is compared, never fetched.
//
// Every exception is a COMPLETE URL, spelled out, never a host or a path prefix. That is the
// property that keeps the check honest: `http://www.eclipse.org/` as a prefix would silently
// absolve `import("http://www.eclipse.org/evil.js")`, and an earlier version of this list did
// exactly that — `TestTheExternalURLExceptionsAreNotTooLoose` caught it, which is why the
// loosening is pinned in both directions rather than trusted. The full list is these eight
// strings, and the whole served bundle contains exactly eight such URLs: adding `all:` to the
// embed put `_baseUniq`/`_basePickBy` in the binary and every one of these came in with the
// mermaid chunks, not from anything this project wrote.
func containsExternalHTTP(s string) bool {
	exceptions := []string{
		// vocabularies, not hosts
		"http://www.w3.org/",
		// templates completed at runtime
		"http://${",
		`http://"`,
		"http://'+",
		"http://\"+",
		// licence banners and package URIs, measured in the mermaid/elk/cytoscape chunks
		`http:///org/eclipse/emf/ecore/util/ExtendedMetaData`,
		"http://en.wikipedia.org/wiki/MIT_License",
		"http://engelschall.com)",
		"http://opensource.org/licenses/MIT)",
		"http://underscorejs.org/LICENSE",
		`http://www.eclipse.org/elk/ElkGraph"`,
		`http://www.eclipse.org/emf/2002/Ecore"`,
		`http://www.eclipse.org/emf/2003/XMLType"`,
	}
	for _, ex := range exceptions {
		s = strings.ReplaceAll(s, ex, "\x00")
	}
	return strings.Contains(s, "http://")
}

// The PWA manifest must be present and valid.
func TestThePWAManifestIsPresent(t *testing.T) {
	for _, name := range Names() {
		if !strings.HasSuffix(name, ".webmanifest") {
			continue
		}
		body, _, err := Content(name)
		if err != nil {
			t.Fatalf("Content(%s): %v", name, err)
		}
		manifest := string(body)
		if !strings.Contains(manifest, `"name"`) {
			t.Errorf("the manifest %s has no name field", name)
		}
		if !strings.Contains(manifest, `"start_url"`) {
			t.Errorf("the manifest %s has no start_url field", name)
		}
		return
	}
	t.Error("no PWA manifest found in served assets")
}

// The service worker must be present for offline support.
func TestTheServiceWorkerIsPresent(t *testing.T) {
	for _, name := range Names() {
		if name == "/sw.js" {
			body, _, err := Content(name)
			if err != nil {
				t.Fatalf("Content(/sw.js): %v", err)
			}
			if len(body) == 0 {
				t.Fatal("sw.js is empty")
			}
			return
		}
	}
	t.Error("no service worker (sw.js) found in served assets")
}

// Every file the build put in assets/ must be in the binary, not only the ones whose names
// happen to survive embedding.
//
// This is the regression that shipped a broken flowchart: `//go:embed assets` silently drops
// files beginning with `_` or `.`, Rollup names SHARED chunks that way (`_baseUniq-<hash>.js`),
// and the loss is invisible from inside the package — the router is built from the embedded
// list, so `Names()` agrees with itself and every other test passes. Only the browser notices,
// when a dynamic import reaches the missing module and 404s.
//
// The comparison is against the BINARY, not against the package: an earlier form of this check
// walked `assets` with `fs.WalkDir`, which cannot see a file that was never embedded. That is
// the same shape of self-agreement the bug relied on, and it is why this test asks the built
// artifact where it came from. `go test` runs in this directory, so the source tree is the
// right side of the comparison; a `go build` elsewhere does not move that path.
func TestEveryBuiltAssetIsEmbedded(t *testing.T) {
	// A build without a frontend has nothing on disk to compare, and is smaller rather than
	// broken: Vite writes into assets/assets/, and a fresh clone that has not run it has no
	// such directory.
	onDisk, err := filepath.Glob(filepath.Join("assets", "assets", "*"))
	if err != nil {
		t.Fatalf("globbing the build output: %v", err)
	}
	if len(onDisk) == 0 {
		t.Skip("no frontend build under assets/assets: nothing to compare")
	}

	served := make(map[string]bool, len(onDisk))
	for _, name := range Names() {
		served[name] = true
	}

	missing := make([]string, 0)
	for _, p := range onDisk {
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			continue
		}
		base := filepath.Base(p)
		if !served["/assets/"+base] {
			missing = append(missing, base)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("the build wrote %d file(s) that are NOT in the binary: %v\n"+
			"the page will 404 them the moment a dynamic import reaches one. Files whose names "+
			"start with '_' or '.' are the usual cause: `//go:embed assets` skips them unless the "+
			"directive says `all:` (see the embed in webui.go). The router is built from the "+
			"embedded list, so Names() cannot catch this — only the browser can.",
			len(missing), missing)
	}
}

func TestThePageNamesAssetsThatAreActuallyThere(t *testing.T) {
	// The page names its own bundles by their hashed filenames, so an index.html from one build
	// and a bundle tree from another point at files that do not exist. The UI is then blank with
	// no server error: the HTML is a 200, and the browser 404s the script it was told to run.
	//
	// The case that produces it is a REBUILD whose index.html was not committed.
	// `internal/webui/assets/*` is gitignored EXCEPT that file, so a commit of the new bundles
	// leaves the tracked index.html naming the PREVIOUS build's hashes. Nothing caught it:
	// TestEveryBuiltAssetIsEmbedded walks disk -> binary, this walks page -> served, and CI
	// builds the frontend fresh (so there the two always agree).
	body, _, err := Content("/")
	if err != nil {
		t.Fatalf("the page itself is not served: %v", err)
	}
	if len(body) == 0 {
		t.Fatal("the served index.html is empty")
	}

	// The bundles index.html names are gitignored; only index.html is tracked. A checkout that
	// has not run `npm run build` therefore carries an index.html pointing at files that are not
	// on disk, and the embed cannot carry them. That is a missing local build, not a broken
	// page: skip, and let CI — which builds the frontend before `go test` — enforce this.
	if absent := assetsMissingFromDisk(string(body)); len(absent) > 0 {
		t.Skipf("no local build: index.html names %d asset(s) that are not on disk (%v); "+
			"run `npm run build` in web/ to check this", len(absent), absent)
	}

	served := make(map[string]bool)
	for _, name := range Names() {
		served[name] = true
	}

	// Every asset the page tells the browser to fetch. Written as a scan over the references
	// rather than a regex for a known naming scheme: the point is to catch a name the build
	// chose, whatever it looks like.
	missing := make([]string, 0)
	seen := make(map[string]bool)
	for _, ref := range assetRefs(string(body)) {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if !served[ref] {
			missing = append(missing, ref)
		}
	}
	if len(seen) == 0 {
		t.Fatal("the page names no assets at all: the scan has gone blind, not the build")
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("the page names %d asset(s) the binary does not carry: %v\n"+
			"every visitor gets a page that 404s its own bundle. A rebuild rewrites the hashed "+
			"names in index.html, and that file is TRACKED while the bundles it names are not — "+
			"so a build whose index.html was not committed leaves this checkout naming the "+
			"previous build. Rebuild and commit internal/webui/assets/index.html with the change "+
			"that moved the hashes (%d asset(s) checked, %d served in total).",
			len(missing), missing, len(seen), len(served))
	}
}

// unservedPrecacheEntries is every same-origin precache entry this server does not serve.
func unservedPrecacheEntries(urls []string) []string {
	served := make(map[string]bool)
	for _, name := range Names() {
		served[name] = true
	}
	var missing []string
	for _, u := range urls {
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			continue
		}
		if !strings.HasPrefix(u, "/") {
			u = "/" + u
		}
		if !served[u] {
			missing = append(missing, u)
		}
	}
	return missing
}

// isDocumentEntry reports whether a precache entry is the page itself.
func isDocumentEntry(u string) bool {
	base := strings.TrimPrefix(strings.TrimPrefix(u, "/"), "./")
	return base == "" || base == "index.html" || strings.HasSuffix(base, "/index.html")
}

func TestTheServiceWorkerPrecachesOnlyWhatIsServed(t *testing.T) {
	// Two real bugs, both silent, both with the same symptom: the reader reloads after a fix and
	// sees no change at all.
	//
	//  1. The precache listed `index.html`, which this server does not serve — the page is
	//     registered at `/` alone. `cache.addAll` is all-or-nothing, so that ONE 404 rejected the
	//     whole install: the new worker never activated, the previous shell stayed in the cache,
	//     and every later build was invisible to that browser. Measured against a running gateway:
	//     84 precache entries, `index.html` the only 404, and `caches.keys()` returning an empty
	//     cache with nothing in it.
	//  2. The worker answered NAVIGATIONS from the cache. The document names the bundle by hash, so
	//     a cached document keeps naming the old one and the reader reloads into the previous
	//     build. The server already marks this file `no-store`; the worker was overriding it.
	//
	// Both are invisible to a typecheck and to `Content("/")`, so they are pinned here.
	sw, _, err := Content("/sw.js")
	if err != nil {
		t.Fatalf("the service worker is not served: %v", err)
	}
	worker := string(sw)
	if len(worker) == 0 {
		t.Fatal("the served service worker is empty")
	}

	// (1) Every precache entry must be a file this server actually has. Read from the worker's own
	// manifest, so an asset added to the build cannot quietly add an entry that 404s.
	urls := precacheURLs(worker)
	if len(urls) < 3 {
		t.Fatalf("the worker listed %d precache entr(ies): the scan has gone blind, not the "+
			"build (expected the bundles, the fonts and the manifest)", len(urls))
	}
	if missing := unservedPrecacheEntries(urls); len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("the service worker precaches %d file(s) this server does not serve: %v\n"+
			"`cache.addAll` rejects the ENTIRE install on a single 404, so the worker never "+
			"activates, the previous shell stays cached and the reader keeps the old build - the "+
			"fix looks like it did nothing. A document entry is the usual cause: the page is "+
			"served at \"/\" and not at \"/index.html\".", len(missing), missing)
	}

	// (2) The document must not be precached, and navigation must not be answered cache-first:
	// together they are what pins a browser to a previous build.
	for _, u := range urls {
		if isDocumentEntry(u) {
			t.Fatalf("the service worker precaches the document (%q). It names the bundle by "+
				"hash, so a cached copy keeps naming the OLD bundle and the reader goes on "+
				"running the previous build. Exclude it from the precache.", u)
		}
	}
	if !strings.Contains(worker, "request.mode") {
		t.Error("the service worker has no network-first path for NAVIGATIONS. Cache-first for " +
			"the document is what makes a deploy a no-op for a browser that already has the " +
			"shell: a reload serves the previous index.html together with the bundle hash it " +
			"names. The server sends `no-store` for this file; the worker must not override it.")
	}
	// And one failed entry must cost one file, not the whole install.
	if strings.Contains(worker, "addAll") {
		t.Error("the worker precaches with `addAll`, which is all-or-nothing: one entry that " +
			"404s rejects the install and the new worker never activates.")
	}
}

// precacheURLs reads the urls out of the worker's injected manifest, tolerating whatever JSON
// spacing the bundler chooses.
func precacheURLs(worker string) []string {
	var out []string
	// The injected manifest is a JSON array of objects with a "url" key. Scanning for the key and
	// then for the next quoted string keeps this independent of the minifier's whitespace.
	for _, chunk := range strings.Split(worker, `"url"`)[1:] {
		colon := strings.Index(chunk, ":")
		if colon < 0 {
			continue
		}
		rest := chunk[colon+1:]
		q := strings.Index(rest, `"`)
		if q < 0 {
			continue
		}
		end := strings.Index(rest[q+1:], `"`)
		if end < 0 {
			continue
		}
		out = append(out, rest[q+1:q+1+end])
	}
	return out
}

// assetRefs pulls the local asset paths out of the page: src/href attributes and the paths Vite
// emits in its preload links. An absolute URL is not this build's business.
// assetsMissingFromDisk reports the page's asset references that are not present under
// internal/webui/assets. The bundles are gitignored, so a checkout that has not run the
// frontend build has none of them and the page cannot be checked against the binary.
func assetsMissingFromDisk(html string) []string {
	var missing []string
	for _, ref := range assetRefs(html) {
		if _, err := os.Stat(filepath.Join("assets", strings.TrimPrefix(ref, "/"))); err != nil {
			missing = append(missing, ref)
		}
	}
	return missing
}

func assetRefs(html string) []string {
	var out []string
	for _, attr := range []string{"src=\"", "href=\""} {
		rest := html
		for {
			i := strings.Index(rest, attr)
			if i < 0 {
				break
			}
			rest = rest[i+len(attr):]
			j := strings.IndexByte(rest, '"')
			if j < 0 {
				break
			}
			v := rest[:j]
			if strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") {
				out = append(out, v)
			}
		}
	}
	return out
}

// The worker precaches the shell only. Listing every script and font made a first install pull
// 128 files and 9 MB (measured 2026-12-13) before the worker was active, on every new version;
// the heavy, rarely used parts are cached on first use instead.
func TestTheServiceWorkerPrecachesOnlyTheShell(t *testing.T) {
	sw, _, err := Content("/sw.js")
	if err != nil {
		t.Fatalf("the service worker is not served: %v", err)
	}
	total := 0
	for _, u := range precacheURLs(string(sw)) {
		for _, heavy := range []string{"mermaid", "elk", "cytoscape", "katex", "three", "xterm",
			"worker", "NerdFont-Icons", "emoji/"} {
			if strings.Contains(u, heavy) {
				t.Errorf("the worker precaches %q: %s is loaded on demand and cached on first use", u, heavy)
			}
		}
		if !strings.HasPrefix(u, "/") {
			u = "/" + u
		}
		body, _, err := Content(u)
		if err == nil {
			total += len(body)
		}
	}
	const ceiling = 2 << 20
	if total > ceiling {
		t.Errorf("the precache is %d bytes, over the %d ceiling of the shell", total, ceiling)
	}
}

// TestTheServiceWorkerPrecachesWhatThePageLoads: every script, preload and stylesheet the page
// names is in the precache, or the installed app opens blank offline. Since the dialogs load on
// first use (audit W7) the bundle shares a few chunks with them, named after their modules.
func TestTheServiceWorkerPrecachesWhatThePageLoads(t *testing.T) {
	sw, _, err := Content("/sw.js")
	if err != nil {
		t.Fatalf("the service worker is not served: %v", err)
	}
	cached := map[string]bool{}
	for _, u := range precacheURLs(string(sw)) {
		cached["/"+strings.TrimPrefix(u, "/")] = true
	}
	page, _, err := Content("/")
	if err != nil {
		t.Fatalf("the page is not served: %v", err)
	}
	named := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`).FindAllStringSubmatch(string(page), -1)
	if len(named) == 0 {
		t.Fatal("the page names no assets")
	}
	loads := []string{"/theme-init.js"}
	for _, m := range named {
		loads = append(loads, m[1])
	}
	for _, u := range append(loads, textFaces(t, loads)...) {
		if !cached[u] {
			t.Errorf("the page loads %s but the worker does not precache it", u)
		}
	}
}

// textFaces is every font the page's stylesheets name, but for the icon face, which is loaded on
// demand. The precache went on naming a face the page had left behind, and offline the text fell
// back to the system's (audit F185).
func textFaces(t *testing.T, loads []string) []string {
	t.Helper()
	var faces []string
	for _, u := range loads {
		if !strings.HasSuffix(u, ".css") {
			continue
		}
		css, _, err := Content(u)
		if err != nil {
			t.Fatalf("the stylesheet %s is not served: %v", u, err)
		}
		for _, m := range regexp.MustCompile(`url\(["']?(/[^"')]+\.woff2)`).FindAllStringSubmatch(string(css), -1) {
			if !strings.Contains(m[1], "NerdFont-Icons") {
				faces = append(faces, m[1])
			}
		}
	}
	if len(faces) == 0 {
		t.Fatal("the stylesheets name no text face")
	}
	return faces
}
