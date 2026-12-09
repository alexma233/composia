package controller

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"forgejo.alexma.top/alexma233/composia/web"
)

func registerWebUI(mux *http.ServeMux) {
	if web.Assets != nil {
		mux.Handle("/api/", http.NotFoundHandler())
		mux.Handle("/", webUIHandler(web.Assets))
	}
}

func webUIHandler(assets fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if info, err := fs.Stat(assets, name); err != nil || info.IsDir() {
			if name != "" && (!strings.Contains(r.Header.Get("Accept"), "text/html") || strings.HasPrefix(name, "_app/")) {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		w.Header().Set("Vary", "Accept-Encoding")
		file, encoding := webAssetVariant(assets, name, strings.Join(r.Header.Values("Accept-Encoding"), ","))
		if file == "" {
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}
		if encoding != "" {
			w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
			w.Header().Set("Content-Encoding", encoding)
		}
		if strings.HasPrefix(name, "_app/immutable/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFileFS(w, r, assets, file) //nolint:gosec // Only existing files in the embedded UI filesystem can be selected.
	})
}

func webAssetVariant(assets fs.FS, name, accept string) (string, string) {
	if accept == "" {
		return name, ""
	}
	weights := make(map[string]float64)
	for field := range strings.SplitSeq(accept, ",") {
		coding, param, hasParam := strings.Cut(field, ";")
		q := 1.0
		if hasParam {
			key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			var err error
			q, err = strconv.ParseFloat(value, 64)
			if !ok || !strings.EqualFold(key, "q") || err != nil || !(q >= 0 && q <= 1) {
				continue
			}
		}
		weights[strings.ToLower(strings.TrimSpace(coding))] = q
	}
	var file, encoding string
	identity, explicit := weights["identity"]
	best := identity
	wildcard, hasWildcard := weights["*"]
	if identity > 0 || (!explicit && (!hasWildcard || wildcard > 0)) {
		file = name
	}
	for _, variant := range []struct{ coding, suffix string }{{"br", ".br"}, {"gzip", ".gz"}} {
		q, ok := weights[variant.coding]
		if !ok {
			q = wildcard
		}
		if q > 0 && (q > best || (q == best && encoding == "")) {
			candidate := name + variant.suffix
			if info, err := fs.Stat(assets, candidate); err == nil && !info.IsDir() {
				file, encoding, best = candidate, variant.coding, q
			}
		}
	}
	return file, encoding
}
