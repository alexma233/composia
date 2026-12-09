package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
)

func TestWebSessionLifecycle(t *testing.T) {
	store := &webSessionStore{sessions: make(map[string]webSession)}
	webKey := config.AccessTokenConfig{Name: "web", Token: "web-key", WebLogin: true}
	cfg := &config.ControllerConfig{AccessTokens: []config.AccessTokenConfig{
		webKey, {Name: "cli", Token: "cli-key"},
	}}
	sessions := newWebSessions(cfg, store)
	const origin = "https://composia.example.com"
	request := func(method, path, body, from string, cookie *http.Cookie) *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), method, origin+path, strings.NewReader(body))
		r.Header.Set("Origin", from)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		return r
	}
	check := func(handler http.HandlerFunc, r *http.Request, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, want %d", r.Method, r.URL.Path, w.Code, want)
		}
		return w
	}
	check(sessions.serveHTTP, request("GET", webSessionPath, "", "", nil), http.StatusUnauthorized)
	check(sessions.serveHTTP, request("POST", webSessionPath, `{"key":"cli-key"}`, origin, nil), http.StatusUnauthorized)
	check(sessions.serveHTTP, request("POST", webSessionPath, `{"key":"web-key"}`, "https://other.example.com", nil), http.StatusForbidden)
	login := func() *http.Cookie {
		t.Helper()
		w := check(sessions.serveHTTP, request("POST", webSessionPath, `{"key":"web-key"}`, origin, nil), http.StatusNoContent)
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("expected session cookie")
		}
		cookie := cookies[0]
		if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Value == webKey.Token || cookie.MaxAge != 86400 {
			t.Fatal("invalid session cookie")
		}
		return cookie
	}
	cookie := login()
	w := check(sessions.serveHTTP, request("GET", webSessionPath, "", "", cookie), http.StatusOK)
	if strings.TrimSpace(w.Body.String()) != `{"name":"web"}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("invalid session response")
	}

	const rpc = "/api/controller/service/Method"
	handler := sessions.authenticateRPC(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(webSessionContextKey{}) != "web" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get(execWebOriginHeader) != origin {
			t.Error("terminal origin must come from the browser Origin header")
		}
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP
	r := request("POST", rpc, "", origin, cookie)
	r.Header.Set(execWebOriginHeader, "https://other.example.com")
	check(handler, r, http.StatusOK)
	r.Header.Set("Sec-Fetch-Site", "same-site")
	check(handler, r, http.StatusUnauthorized)
	check(handler, request("POST", rpc, "", "", cookie), http.StatusUnauthorized)
	check(sessions.serveHTTP, request("DELETE", webSessionPath, "", origin, cookie), http.StatusNoContent)
	check(handler, request("POST", rpc, "", origin, cookie), http.StatusUnauthorized)

	cookie = login()
	check(newWebSessions(cfg, store).serveHTTP, request("GET", webSessionPath, "", "", cookie), http.StatusOK)
	newWebSessions(&config.ControllerConfig{}, store)
	sessions = newWebSessions(cfg, store)
	check(sessions.serveHTTP, request("GET", webSessionPath, "", "", cookie), http.StatusUnauthorized)
	cookie = login()
	entry := store.sessions[cookie.Value]
	entry.expiresAt = time.Now().Add(-time.Second)
	store.sessions[cookie.Value] = entry
	check(sessions.serveHTTP, request("GET", webSessionPath, "", "", cookie), http.StatusUnauthorized)
}

func TestWebRequestOriginAllowsPlainHTTPOnlyOnLoopback(t *testing.T) {
	for _, host := range []string{"localhost:7001", "127.0.0.1:7001", "[::1]:7001", "example.com"} {
		origin := "http://" + host
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, origin+webSessionPath, nil)
		r.Header.Set("Origin", origin)
		if got := webRequestOrigin(r); (got != "") != (host != "example.com") {
			t.Errorf("webRequestOrigin(%q) = %q", origin, got)
		}
	}
}
