package controller

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"github.com/google/uuid"
)

const (
	webSessionPath   = rpcutil.ControllerAPIBasePath + "/session"
	webSessionCookie = "composia_web_session"
	webSessionTTL    = 24 * time.Hour
)

type webSession struct {
	key       [32]byte
	expiresAt time.Time
}

type webSessionStore struct {
	mu       sync.Mutex
	sessions map[string]webSession
	active   *webSessions
}

type webSessions struct {
	*webSessionStore
	keys map[[32]byte]string
}

type webSessionContextKey struct{}

type webSessionDigestKey struct{}

func newWebSessions(cfg *config.ControllerConfig, store *webSessionStore) *webSessions {
	s := prepareWebSessions(cfg, store)
	s.activate()
	return s
}

func prepareWebSessions(cfg *config.ControllerConfig, store *webSessionStore) *webSessions {
	s := &webSessions{webSessionStore: store, keys: make(map[[32]byte]string)}
	for _, key := range cfg.AccessTokens {
		if key.WebLogin && (key.Enabled == nil || *key.Enabled) {
			s.keys[sha256.Sum256([]byte(key.Token))] = key.Name
		}
	}
	return s
}

func (s *webSessions) activate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = s
	maps.DeleteFunc(s.sessions, func(_ string, session webSession) bool { return s.keys[session.key] == "" })
}

func (s *webSessions) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		if name, _ := s.lookup(r); name != "" {
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(map[string]string{"name": name}); err != nil {
				log.Printf("write web session response: %v", err)
			}
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "GET, POST, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	origin := webRequestOrigin(r)
	if origin == "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	cookie := &http.Cookie{ //nolint:gosec // webRequestOrigin permits non-secure cookies only for loopback HTTP.
		Name: webSessionCookie, Path: rpcutil.ControllerAPIBasePath,
		HttpOnly: true, Secure: strings.HasPrefix(origin, "https://"), SameSite: http.SameSiteStrictMode,
	}
	if r.Method == http.MethodDelete {
		s.revoke(r)
		cookie.MaxAge = -1
		http.SetCookie(w, cookie)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var login struct {
		Key string `json:"key"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	if err := json.Unmarshal(body, &login); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	digest := sha256.Sum256([]byte(login.Key))
	var name string
	for key, subject := range s.keys {
		if subtle.ConstantTimeCompare(digest[:], key[:]) == 1 {
			name = subject
		}
	}
	if name == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	now := time.Now()
	s.mu.Lock()
	// A login that was reading its body during rotation must not recreate a revoked session.
	if s.active.keys[digest] != name {
		s.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if previous, err := r.Cookie(webSessionCookie); err == nil {
		delete(s.sessions, previous.Value)
	}
	for id, session := range s.sessions {
		if !session.expiresAt.After(now) {
			delete(s.sessions, id)
		}
	}
	if len(s.sessions) >= 1024 {
		s.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	cookie.Value = uuid.NewString()
	cookie.MaxAge = int(webSessionTTL.Seconds())
	s.sessions[cookie.Value] = webSession{key: digest, expiresAt: now.Add(webSessionTTL)}
	s.mu.Unlock()
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

func (s *webSessions) lookup(r *http.Request) (string, [32]byte) {
	cookie, err := r.Cookie(webSessionCookie)
	if err != nil {
		return "", [32]byte{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[cookie.Value]
	if !ok || s.active.keys[session.key] != s.keys[session.key] {
		return "", [32]byte{}
	}
	name := s.keys[session.key]
	if name == "" || !session.expiresAt.After(time.Now()) {
		delete(s.sessions, cookie.Value)
		return "", [32]byte{}
	}
	return name, session.key
}

func (s *webSessions) revoke(r *http.Request) {
	if cookie, err := r.Cookie(webSessionCookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, cookie.Value)
		s.mu.Unlock()
	}
}

func (s *webSessions) authenticateRPC(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			if name, key := s.lookup(r); name != "" {
				if origin := webRequestOrigin(r); origin != "" {
					w.Header().Set("Cache-Control", "private, no-store")
					ctx := context.WithValue(r.Context(), webSessionContextKey{}, name)
					r = r.Clone(context.WithValue(ctx, webSessionDigestKey{}, key))
					r.Header.Set(execWebOriginHeader, origin)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func webRequestOrigin(r *http.Request) string {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return ""
	}
	origin := r.Header.Get("Origin")
	u, err := url.Parse(origin)
	if err != nil || !strings.EqualFold(u.Host, r.Host) || origin != u.Scheme+"://"+u.Host {
		return ""
	}
	if u.Scheme == "https" {
		return origin
	}
	if u.Scheme == "http" && r.TLS == nil {
		host := u.Hostname()
		if host == "localhost" || net.ParseIP(host).IsLoopback() {
			return origin
		}
	}
	return ""
}
