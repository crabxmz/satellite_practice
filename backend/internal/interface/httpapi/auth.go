package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Auth authenticates operators and issues session tokens.
//
// Safety rules such as four-eyes approval are only as strong as the
// identity behind them. When Auth is enabled, the operator is taken from a
// server-issued session token, never from a client-supplied header. A
// production deployment would delegate to SSO (OIDC) and map identity-provider
// groups to roles. The parts that matter here would stay the same: the server
// decides who you are, and every mutation is attributed to that identity.
type Auth struct {
	mu       sync.Mutex
	accounts map[string][32]byte // username -> sha256(password); demo only
	sessions map[string]session
	ttl      time.Duration
	now      func() time.Time
}

type session struct {
	user    string
	expires time.Time
}

// NewAuth creates an authenticator for the given username → password map.
func NewAuth(accounts map[string]string, now func() time.Time) *Auth {
	a := &Auth{accounts: map[string][32]byte{}, sessions: map[string]session{}, ttl: 12 * time.Hour, now: now}
	if a.now == nil {
		a.now = time.Now
	}
	for u, p := range accounts {
		a.accounts[u] = sha256.Sum256([]byte(p))
	}
	return a
}

// Users lists account names (for the demo sign-in screen).
func (a *Auth) Users() []string {
	out := make([]string, 0, len(a.accounts))
	for u := range a.accounts {
		out = append(out, u)
	}
	slices.Sort(out)
	return out
}

func (a *Auth) login(user, password string) (string, time.Time, bool) {
	want, ok := a.accounts[user]
	got := sha256.Sum256([]byte(password))
	if !ok || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
		return "", time.Time{}, false
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)
	exp := a.now().Add(a.ttl)
	a.mu.Lock()
	a.sessions[token] = session{user: user, expires: exp}
	a.mu.Unlock()
	return token, exp, true
}

func (a *Auth) identify(token string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[token]
	if !ok {
		return "", false
	}
	if a.now().After(s.expires) {
		delete(a.sessions, token)
		return "", false
	}
	return s.user, true
}

func (a *Auth) logout(token string) {
	a.mu.Lock()
	delete(a.sessions, token)
	a.mu.Unlock()
}

type ctxKey struct{}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if t, ok := strings.CutPrefix(h, "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

// authenticate attaches the operator identity to the request. With auth
// enabled, every state-changing request must carry a valid session token,
// and the legacy X-Operator header is ignored so it cannot be used to
// impersonate someone. Without auth (local development and tests), the
// header is trusted.
func authenticate(a *Auth, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a == nil {
			if op := r.Header.Get("X-Operator"); op != "" {
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, op))
			}
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("X-Operator")
		if user, ok := a.identify(bearer(r)); ok {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, user))
		} else if mutating(r) && !strings.HasPrefix(r.URL.Path, "/api/v1/session") && strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "sign in to make changes")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func mutating(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// operator returns the authenticated operator ("" if anonymous).
func operator(r *http.Request) string {
	v, _ := r.Context().Value(ctxKey{}).(string)
	return v
}

type sessionHandlers struct {
	auth *Auth
}

func (s *sessionHandlers) create(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusNotFound, "not_found", "authentication is disabled on this server")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	token, exp, ok := s.auth.login(strings.TrimSpace(req.Username), req.Password)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "unknown user or wrong password")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "operator": req.Username, "expiresAt": exp.UTC()})
}

func (s *sessionHandlers) get(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"authEnabled": false, "operator": operator(r)})
		return
	}
	op := operator(r)
	if op == "" {
		writeJSON(w, http.StatusOK, map[string]any{"authEnabled": true, "operator": "", "accounts": s.auth.Users()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authEnabled": true, "operator": op, "accounts": s.auth.Users()})
}

func (s *sessionHandlers) remove(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		s.auth.logout(bearer(r))
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "signed out"})
}
