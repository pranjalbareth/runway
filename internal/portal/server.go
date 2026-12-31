/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
// Package portal is Runway's self-service web page: a small JSON API and the
// event stream behind it. It is a thin layer over the Kubernetes API. Every
// answer is a read and every button a write made as the signed-in user, so
// Kubernetes decides what anybody may see or do.
package portal

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// The page itself is a React app in web/. `make web` builds it into dist, and
// the binary carries it, so nothing but this program is needed at run time.
//
//go:embed all:dist
var distFS embed.FS

const (
	// MaxEnvironments mirrors the webhook's per-owner limit. It is only
	// used to show "2 of 3"; the webhook is what enforces it.
	MaxEnvironments = 3
	// keepAlive is how often an idle event stream sends a comment line, so
	// proxies do not close it.
	keepAlive = 25 * time.Second
	// rewatchPause is how long to wait before watching again after the API
	// server closes a watch.
	rewatchPause = time.Second

	// csrfHeader has to be on every request that changes something. Browsers
	// will not let another site add a header of its own to a request, so
	// requiring one blocks cross-site request forgery.
	csrfHeader = "X-Runway-Request"

	// maxBody is far more than any request of the page needs.
	maxBody = 256 << 10

	// contentPolicy lets the page load only what this program serves. Styles
	// may be set from script, because bars and diagrams compute their size.
	contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; " +
		"font-src 'self'; img-src 'self' data:; connect-src 'self'; manifest-src 'self'; " +
		"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

// Server serves the portal.
type Server struct {
	Clients *Clients
	Auth    Authenticator
	Log     logr.Logger
	// Now is the clock used for countdowns. Defaults to time.Now.
	Now func() time.Time
}

// Handler builds the HTTP routes.
func (s *Server) Handler() (http.Handler, error) {
	if s.Now == nil {
		s.Now = time.Now
	}
	dist, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /", page(dist))
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, _ *http.Request) {
		s.fail(w, problem{Status: http.StatusNotFound, Message: "There is no such address."})
	})
	if s.Auth.DevLogin() {
		mux.HandleFunc("POST /api/login", s.login)
		mux.HandleFunc("POST /api/logout", s.logout)
	}

	for route, h := range map[string]handler{
		"GET /api/catalog":                                  s.catalog,
		"GET /api/environments":                             s.environments,
		"POST /api/environments":                            s.create,
		"GET /api/environments/{name}":                      s.environment,
		"PUT /api/environments/{name}":                      s.update,
		"DELETE /api/environments/{name}":                   s.remove,
		"POST /api/environments/{name}/extend":              s.extend,
		"GET /api/environments/{name}/events":               s.kubernetesEvents,
		"GET /api/environments/{name}/logs/{pod}":           s.podLogs,
		"GET /api/environments/{name}/credentials/{secret}": s.credentials,
		"GET /api/activity":                                 s.activity,
		"GET /api/records":                                  s.records,
		"GET /api/records/{name}":                           s.record,
		"GET /api/records/{name}/logs":                      s.savedLogs,
		"GET /api/connections":                              s.connections,
		"PUT /api/connections":                              s.setCloud,
		"GET /api/events":                                   s.events,
	} {
		mux.HandleFunc(route, s.signedIn(h))
	}
	return secured(mux), nil
}

// secured adds the headers every answer has, and refuses changes that were not
// sent by this page's own scripts.
func secured(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(csrfHeader) == "" {
			writeJSON(w, http.StatusForbidden, problem{Message: "This request did not come from the portal page."})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// page serves the built files, and index.html for every other address: the
// page itself decides what /environments/pr-1 shows.
func page(dist fs.FS) http.HandlerFunc {
	files := http.FileServerFS(dist)
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if info, err := fs.Stat(dist, name); name != "" && err == nil && !info.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// These names contain a hash of the content.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "The page was not built. Run `make web` and build again.", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}
}

// call is one request of a signed-in user.
type call struct {
	w    http.ResponseWriter
	r    *http.Request
	user string
	// kube acts as that user.
	kube *UserClient
}

// handler answers a call. A returned error becomes one plain sentence.
type handler func(c call) error

// signedIn finds out who is asking and gives the handler their client.
func (s *Server) signedIn(next handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.Auth.User(r)
		if !ok {
			s.fail(w, problem{Status: http.StatusUnauthorized, Message: "You are not signed in."})
			return
		}
		kube, err := s.Clients.For(user)
		if err != nil {
			s.Log.Error(err, "Building a client", "user", user)
			s.fail(w, problem{Status: http.StatusBadGateway, Message: "The portal could not reach the cluster."})
			return
		}
		c := call{w: w, r: r, user: user, kube: kube}
		if err := next(c); err != nil {
			p := explain(err)
			if c.dryRun() && p.Status < http.StatusInternalServerError {
				// "Would you accept this?" was answered, with "no, because".
				_ = c.reply(checked{Problem: &p})
				return
			}
			s.fail(w, p)
		}
	}
}

// problem is every error the page gets to see.
type problem struct {
	Status  int    `json:"-"`
	Message string `json:"message"`
	// Fields holds the message for each field of the form that has one, by its
	// path in the Environment, for example "spec.size".
	Fields map[string]string `json:"fields,omitempty"`
}

func (p problem) Error() string { return p.Message }

// refuse is a problem with something the page sent.
func refuse(format string, args ...any) error {
	return problem{Status: http.StatusBadRequest, Message: fmt.Sprintf(format, args...)}
}

// explain turns any error into something to show to a person.
func explain(err error) problem {
	if p, ok := errors.AsType[problem](err); ok {
		return p
	}
	p := problem{Status: http.StatusBadGateway, Message: friendly(err), Fields: fieldMessages(err)}
	if status := apierrors.APIStatus(nil); errors.As(err, &status) && status.Status().Code >= 400 {
		p.Status = int(status.Status().Code)
	}
	return p
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	p := explain(err)
	writeJSON(w, p.Status, p)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (c call) reply(body any) error {
	writeJSON(c.w, http.StatusOK, body)
	return nil
}

func (c call) read(into any) error {
	if err := json.NewDecoder(c.r.Body).Decode(into); err != nil {
		return refuse("The request could not be read: %v.", err)
	}
	return nil
}

// --- signing in ------------------------------------------------------------

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Name string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	name := strings.ToLower(strings.TrimSpace(body.Name))
	if !devNamePattern.MatchString(name) {
		s.fail(w, refuse("Use up to 30 lowercase letters, numbers and dashes."))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: devCookie, Value: name, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: devCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, struct{}{})
}

// session says who is signed in, or null. Asking is not an error, so it is the
// one address that answers without a user.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.Auth.User(r); !ok {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	s.signedIn(s.whoami)(w, r)
}

// whoami also says what the page should offer this user.
func (s *Server) whoami(c call) error {
	admin, err := c.may("patch", "connections")
	if err != nil {
		return err
	}
	return c.reply(map[string]any{
		"user": c.user, "name": displayName(c.user), "devLogin": s.Auth.DevLogin(), "admin": admin, "limit": MaxEnvironments,
	})
}
