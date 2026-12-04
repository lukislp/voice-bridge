// Package httpserver is the HTTP adapter of the link endpoints (ADR 0001, section 6): the
// authorize page and its form, the callback from the user's server, the token endpoint, the
// static files of the page and a health check. It turns the results of internal/linking into
// HTTP answers and renders the address page. It writes no log.
package httpserver

import (
	"context"
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/lukislp/voice-bridge/internal/linking"
)

// Paths of the link host (ADR 0001, section 12: the Worker's route allow-list).
const (
	PathAuthorize = "/oauth/authorize"
	PathCallback  = "/oauth/callback"
	PathToken     = "/oauth/token" //nolint:gosec // a path, not a credential
	PathStatic    = "/static/"
	PathHealth    = "/healthz"
)

// maxFormBytes caps a form body.
const maxFormBytes = 16 << 10

// contentSecurityPolicy allows nothing but the page's own style sheet and the form. The form
// target redirects to the user's own server, which form-action must allow.
const contentSecurityPolicy = "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self' https:; base-uri 'none'; frame-ancestors 'none'"

//go:embed static
var staticFiles embed.FS

// Linking is the part of the linking service this adapter calls.
type Linking interface {
	Authorize(q url.Values) linking.Result
	Submit(ctx context.Context, form url.Values, src linking.Source) linking.Result
	Callback(ctx context.Context, q url.Values, bindCookie string) linking.Result
	Token(ctx context.Context, req linking.TokenRequest) linking.TokenResult
	ValidRedirect(loc string) bool
}

// BindCookieName is the browser binding cookie (ADR 0001, section 6). The __Host- prefix makes
// the browser refuse it without Secure, with a Domain or with a Path other than /. The edge
// Worker forwards exactly this cookie: Set-Cookie on POST /oauth/authorize, Cookie on GET
// /oauth/callback.
const BindCookieName = "__Host-vb_bind"

// bindCookieMaxAge is the lifetime of the cookie in seconds: the link state's 10 minutes.
const bindCookieMaxAge = 600

// Ready reports whether the function can serve requests (for example: its keys are loaded).
// A nil Ready means always ready.
type Ready func(ctx context.Context) error

// Option configures New.
type Option func(*options)

type options struct{ ready Ready }

// WithReady makes the health check answer 503 while ready fails.
func WithReady(ready Ready) Option { return func(o *options) { o.ready = ready } }

// New returns the handler of the link endpoints.
func New(svc Linking, opts ...Option) http.Handler {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	mux := http.NewServeMux()
	h := &handler{svc: svc}
	mux.HandleFunc(PathAuthorize, h.authorize)
	mux.HandleFunc(PathCallback, h.callback)
	mux.HandleFunc(PathToken, h.token)
	mux.Handle(PathHealth, Health(o.ready))
	mux.HandleFunc(PathStatic+"style.css", styleSheet)
	return secureHeaders(mux)
}

type handler struct{ svc Linking }

// secureHeaders sets the headers every answer carries.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		// same-origin, not no-referrer: with no-referrer a browser sends `Origin: null` on the address
		// form's POST, and the same-origin check (ADR 0001, section 6, step 3) refuses it. same-origin
		// still sends no Referer to any other site, the user's server included.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// Marks the answer as this function's own, so the edge can tell a deliberate 502/503
		// page from a platform error. The edge reads it and never forwards it.
		h.Set("X-VB-Origin", "link")
		next.ServeHTTP(w, r)
	})
}

// styleSheet serves the page's only style sheet; nothing else under /static/ exists.
func styleSheet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	data, err := staticFiles.ReadFile("static/style.css")
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	_, _ = w.Write(data)
}

// Health answers the health check: 200 "ok" when ready (or when ready is nil), 503 otherwise,
// without naming the cause. The Lambda Web Adapter polls it before the first request, so a
// readiness check that loads the keys also loads them before Alexa's first request arrives, and
// a start whose keys cannot be loaded fails as a function error, which the error alarm counts.
func Health(ready Ready) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if ready != nil {
			if err := ready(r.Context()); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, "unavailable\n")
				return
			}
		}
		_, _ = io.WriteString(w, "ok\n")
	})
}

func (h *handler) authorize(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.write(w, r, h.svc.Authorize(r.URL.Query()))
	case http.MethodPost:
		form, ok := readForm(w, r)
		if !ok {
			return
		}
		src := linking.Source{Origin: r.Header.Get("Origin"), FetchSite: r.Header.Get("Sec-Fetch-Site")}
		h.write(w, r, h.svc.Submit(r.Context(), form, src))
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (h *handler) callback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var bind string
	if c, err := r.Cookie(BindCookieName); err == nil {
		bind = c.Value
	}
	h.write(w, r, h.svc.Callback(r.Context(), r.URL.Query(), bind))
}

func (h *handler) token(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	form, ok := readForm(w, r)
	if !ok {
		return
	}
	req := linking.TokenRequest{Form: form}
	if user, secret, has := clientCredentials(r); has {
		// RFC 6749, section 2.3.1: both parts are form-encoded before Basic encoding.
		u, err1 := url.QueryUnescape(user)
		s, err2 := url.QueryUnescape(secret)
		if err1 != nil || err2 != nil {
			writeJSON(w, http.StatusBadRequest, linking.TokenBody{Error: "invalid_request"})
			return
		}
		req.Basic, req.BasicUser, req.BasicSecret = true, u, s
	}
	res := h.svc.Token(r.Context(), req)
	if res.BasicChallenge {
		w.Header().Set("WWW-Authenticate", `Basic realm="token"`)
	}
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, res.Status, res.Body)
}

// ClientAuthorizationHeader carries the assistant's Basic credentials when the edge in front of
// the link function needs the Authorization header for its own request signature (ADR 0001,
// section 12). When present it is used instead of Authorization.
const ClientAuthorizationHeader = "X-VB-Client-Authorization"

// clientCredentials reads the Basic credentials of the token endpoint.
func clientCredentials(r *http.Request) (user, secret string, ok bool) {
	if v := r.Header.Get(ClientAuthorizationHeader); v != "" {
		shadow := &http.Request{Header: http.Header{"Authorization": {v}}}
		return shadow.BasicAuth()
	}
	return r.BasicAuth()
}

// readForm reads an application/x-www-form-urlencoded body of at most maxFormBytes.
func readForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	ct := r.Header.Get("Content-Type")
	if mt, _, _ := strings.Cut(ct, ";"); strings.TrimSpace(strings.ToLower(mt)) != "application/x-www-form-urlencoded" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxFormBytes+1))
	if err != nil || len(body) > maxFormBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil, false
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return nil, false
	}
	return form, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// write turns a linking result into an answer.
func (h *handler) write(w http.ResponseWriter, r *http.Request, res linking.Result) {
	switch {
	case res.SetBindCookie != "":
		http.SetCookie(w, &http.Cookie{Name: BindCookieName, Value: res.SetBindCookie, Path: "/", MaxAge: bindCookieMaxAge,
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	case res.ClearBindCookie:
		http.SetCookie(w, &http.Cookie{Name: BindCookieName, Value: "", Path: "/", MaxAge: -1,
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	if res.Kind == linking.Redirect {
		// Redirect targets come from internal/linking only; this last check refuses anything
		// that is not an assistant redirect URI of the profile or a connect page of a server
		// that passes the address rules, so a bug elsewhere cannot make an open redirect.
		if !h.isValidRedirect(res.Location) {
			w.Header().Del("Set-Cookie")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Location", res.Location)
		w.WriteHeader(res.Status)
		return
	}
	lang := language(r.Header.Get("Accept-Language"))
	view := pageView{Lang: lang, T: textsFor(lang), Page: res.Page, Form: res.Kind == linking.ShowAddressPage}
	view.Message = view.T.message(res.Page)
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(res.Status)
	_ = pageTemplate.Execute(w, view)
}

// isValidRedirect is the last-line check of a redirect target (linking.Service.ValidRedirect).
func (h *handler) isValidRedirect(loc string) bool { return h.svc.ValidRedirect(loc) }

type pageView struct {
	Lang    string
	T       texts
	Page    linking.Page
	Form    bool
	Message string
}

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="same-origin">
<title>{{.Page.DisplayName}}</title>
<link rel="stylesheet" href="/static/style.css">
</head>
<body>
<main>
<h1>{{.Page.DisplayName}}</h1>
{{if .Form}}<p>{{.T.Intro}}</p>{{end}}
{{if .Message}}<p class="problem" role="alert">{{.Message}}</p>{{end}}
{{if .Form}}<form method="post" action="/oauth/authorize">
<label for="address">{{.T.Label}}</label>
<input id="address" name="address" type="text" inputmode="url" autocomplete="url" autocapitalize="none" spellcheck="false" required placeholder="{{.T.Placeholder}}" value="{{.Page.Address}}">
<input type="hidden" name="response_type" value="{{.Page.Params.ResponseType}}">
<input type="hidden" name="client_id" value="{{.Page.Params.ClientID}}">
<input type="hidden" name="redirect_uri" value="{{.Page.Params.RedirectURI}}">
<input type="hidden" name="state" value="{{.Page.Params.State}}">
<input type="hidden" name="code_challenge" value="{{.Page.Params.CodeChallenge}}">
<input type="hidden" name="code_challenge_method" value="{{.Page.Params.CodeChallengeMethod}}">
<button type="submit">{{.T.Continue}}</button>
</form>{{end}}
{{if .Page.RetryURL}}<p><a href="{{.Page.RetryURL}}">{{.T.Retry}}</a></p>{{end}}
</main>
</body>
</html>
`))
