package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestWebUIServesDeepLinksWithoutFallingBackForAssets(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":          {Data: []byte("<html>Composia</html>")},
		"_app/immutable/x.js": {Data: []byte("export {};")},
	}
	handler := webUIHandler(assets)
	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/nodes/main/docker/containers", http.StatusOK, "<html>Composia</html>"},
		{"/_app/immutable/x.js", http.StatusOK, "export {};"},
		{"/_app/immutable/missing.js", http.StatusNotFound, "404 page not found\n"},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, test.path, nil)
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != test.status || w.Body.String() != test.body {
			t.Errorf("%s: got %d %q", test.path, w.Code, w.Body.String())
		}
	}
}

func TestWebUINegotiatesPrecompressedAssets(t *testing.T) {
	handler := webUIHandler(fstest.MapFS{
		"index.html":    {Data: []byte("plain")},
		"index.html.br": {Data: []byte("brotli")},
		"index.html.gz": {Data: []byte("gzip")},
	})
	for _, tc := range []struct{ accept, encoding, body string }{
		{"", "", "plain"},
		{"gzip, br", "br", "brotli"},
		{"br;q=0.5, gzip", "gzip", "gzip"},
		{"gzip;q=0, *;q=0.1", "br", "brotli"},
		{"identity;q=1, br;q=0.5", "", "plain"},
		{"br;q=0, gzip;q=0", "", "plain"},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/services", nil)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Accept-Encoding", tc.accept)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.String() != tc.body || w.Header().Get("Content-Encoding") != tc.encoding || w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("Accept-Encoding %q: status %d, body %q, headers %v", tc.accept, w.Code, w.Body, w.Header())
		}
	}
}
