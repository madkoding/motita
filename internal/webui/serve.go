package webui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
)

// The caching and compression of the page's files.
//
// Measured (2026-12-13): every file was sent with `no-store` and uncompressed, the content-hashed
// bundles included. A cold load moved 734 KB of script and 172 KB of style instead of 246 + 32 KB
// gzipped, and nothing was reused between loads that the service worker did not answer, such as a
// phone on the network or a page whose worker was being replaced.

// Cache-Control values, by kind of file.
const (
	// CacheForever is for Vite's content-hashed output under /assets/: a new build has new names,
	// so a copy can never be stale.
	CacheForever = "public, max-age=31536000, immutable"
	// CacheRevalidate is for files with fixed names (fonts, icons, the background): kept, and
	// checked with the ETag before each use, which costs a 304 when nothing changed.
	CacheRevalidate = "no-cache"
	// CacheNever is for the files that decide which build runs: a stale page or worker is running
	// code that no longer exists, and nobody can explain the failure it causes.
	CacheNever = "no-store"
)

// Served is one file ready to send.
type Served struct {
	Body  []byte
	Gzip  []byte // nil when the type does not compress (images, fonts) or it would not shrink
	ETag  string
	Type  string
	Cache string
}

var (
	servedMu sync.Mutex
	served   = map[string]*Served{}
)

// Serve returns the file at a URL path, compressed and tagged once for the life of the process.
func Serve(name string) (*Served, error) {
	servedMu.Lock()
	defer servedMu.Unlock()
	if s, ok := served[name]; ok {
		return s, nil
	}
	body, ctype, err := Content(name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	s := &Served{
		Body:  body,
		Gzip:  gzipped(ctype, body),
		ETag:  `"` + hex.EncodeToString(sum[:8]) + `"`,
		Type:  ctype,
		Cache: CachePolicy(name),
	}
	served[name] = s
	return s, nil
}

// CachePolicy is the Cache-Control a URL path is served with.
func CachePolicy(name string) string {
	switch {
	case strings.HasPrefix(name, "/assets/"):
		return CacheForever
	case name == "/" || name == "/sw.js" || name == "/registerSW.js":
		return CacheNever
	default:
		return CacheRevalidate
	}
}

// compressible says whether a type is text that gzip shrinks; images and fonts already are packed.
func compressible(ctype string) bool {
	return strings.HasPrefix(ctype, "text/") ||
		strings.HasPrefix(ctype, "image/svg") ||
		strings.HasPrefix(ctype, "application/manifest")
}

// gzipWriter is the compressor, a seam so a test can make it fail: on a bytes.Buffer it cannot.
var gzipWriter = func(buf *bytes.Buffer) (interface {
	Write([]byte) (int, error)
	Close() error
}, error) {
	return gzip.NewWriterLevel(buf, gzip.BestCompression)
}

// gzipped is body compressed, or nil when it should be sent as it is.
func gzipped(ctype string, body []byte) []byte {
	if !compressible(ctype) {
		return nil
	}
	var buf bytes.Buffer
	zw, err := gzipWriter(&buf)
	if err != nil {
		return nil
	}
	if _, err := zw.Write(body); err != nil {
		return nil
	}
	if err := zw.Close(); err != nil {
		return nil
	}
	if buf.Len() >= len(body) {
		return nil
	}
	return buf.Bytes()
}

// AcceptsGzip reads an Accept-Encoding header.
func AcceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		coding, q, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.TrimSpace(coding) != "gzip" {
			continue
		}
		return strings.ReplaceAll(strings.TrimSpace(q), " ", "") != "q=0"
	}
	return false
}
