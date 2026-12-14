package webui

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"testing"
)

// The hashed bundles are kept for good, the document and the worker never, the rest revalidated.
func TestCachePolicyByPath(t *testing.T) {
	cases := map[string]string{
		"/assets/index-abc.js":  CacheForever,
		"/":                     CacheNever,
		"/sw.js":                CacheNever,
		"/registerSW.js":        CacheNever,
		"/icon.svg":             CacheRevalidate,
		"/Sansation-Bold.woff2": CacheRevalidate,
	}
	for path, want := range cases {
		if got := CachePolicy(path); got != want {
			t.Errorf("CachePolicy(%q) = %q, want %q", path, got, want)
		}
	}
}

// Serve tags and compresses a file once, and hands the same copy back afterwards.
func TestServeCompressesTextOnceAndTagsIt(t *testing.T) {
	s, err := Serve("/")
	if err != nil {
		t.Fatalf("Serve(/): %v", err)
	}
	if s.Cache != CacheNever || !strings.HasPrefix(s.Type, "text/html") || len(s.ETag) < 4 {
		t.Fatalf("unexpected served file: cache %q type %q etag %q", s.Cache, s.Type, s.ETag)
	}
	again, _ := Serve("/")
	if again != s {
		t.Fatal("the second Serve made a new copy instead of reusing the first")
	}
	if s.Gzip != nil {
		zr, err := gzip.NewReader(bytes.NewReader(s.Gzip))
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		plain, _ := io.ReadAll(zr)
		if !bytes.Equal(plain, s.Body) {
			t.Fatal("the gzipped copy does not decompress to the body")
		}
	}
	if _, err := Serve("/nope"); err == nil {
		t.Fatal("an unknown file must be an error")
	}
}

func TestGzippedSkipsWhatDoesNotShrink(t *testing.T) {
	if gzipped("image/png", []byte("x")) != nil {
		t.Error("an image must be sent as it is")
	}
	if gzipped("text/plain", []byte("x")) != nil {
		t.Error("a body that does not shrink must be sent as it is")
	}
	long := []byte(strings.Repeat("motita ", 200))
	for _, ctype := range []string{"text/css", "image/svg+xml", "application/manifest+json"} {
		if gzipped(ctype, long) == nil {
			t.Errorf("%s must be compressed", ctype)
		}
	}
}

type failingWriter struct{ write, close error }

func (f failingWriter) Write(p []byte) (int, error) { return len(p), f.write }
func (f failingWriter) Close() error                { return f.close }

func TestGzippedFallsBackWhenTheCompressorFails(t *testing.T) {
	real := gzipWriter
	defer func() { gzipWriter = real }()
	long := []byte(strings.Repeat("motita ", 200))
	boom := errors.New("boom")
	for name, w := range map[string]func(*bytes.Buffer) (interface {
		Write([]byte) (int, error)
		Close() error
	}, error){
		"new": func(*bytes.Buffer) (interface {
			Write([]byte) (int, error)
			Close() error
		}, error) {
			return nil, boom
		},
		"write": func(*bytes.Buffer) (interface {
			Write([]byte) (int, error)
			Close() error
		}, error) {
			return failingWriter{write: boom}, nil
		},
		"close": func(*bytes.Buffer) (interface {
			Write([]byte) (int, error)
			Close() error
		}, error) {
			return failingWriter{close: boom}, nil
		},
	} {
		gzipWriter = w
		if gzipped("text/css", long) != nil {
			t.Errorf("%s failure: want the body sent as it is", name)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	cases := map[string]bool{
		"":                      false,
		"br":                    false,
		"gzip":                  true,
		"br, gzip, deflate":     true,
		"gzip;q=0":              false,
		"gzip; q=0":             false,
		"gzip;q=0.5":            true,
		"identity, gzip ;q=1.0": true,
	}
	for header, want := range cases {
		if got := AcceptsGzip(header); got != want {
			t.Errorf("AcceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}
