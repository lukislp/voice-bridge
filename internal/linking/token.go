package linking

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Token endpoint parameters and errors (RFC 6749, sections 4.1.3, 5.1, 5.2 and 6).
const (
	paramGrantType       = "grant_type"
	paramRefreshToken    = "refresh_token"
	paramCodeVerifier    = "code_verifier"
	paramClientSecret    = "client_secret"
	grantCode            = "authorization_code"
	grantRefresh         = "refresh_token"
	errInvalidClient     = "invalid_client"
	errInvalidGrant      = "invalid_grant"
	errUnsupportedGrant  = "unsupported_grant_type"
	errServer            = "server_error"
	tokenTypeBearer      = "bearer"
	accessExpiresSeconds = 3600
)

// TokenRequest is a call of the token endpoint as the HTTP adapter reads it.
type TokenRequest struct {
	// Form is the form body.
	Form url.Values
	// Basic holds the client credentials of an Authorization: Basic header, when present,
	// already form-decoded (RFC 6749, section 2.3.1).
	Basic                  bool
	BasicUser, BasicSecret string
}

// TokenBody is the JSON body of a token endpoint answer.
type TokenBody struct {
	AccessToken  string `json:"access_token,omitempty"`
	TokenType    string `json:"token_type,omitempty"`
	ExpiresIn    int    `json:"expires_in,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Error        string `json:"error,omitempty"`
}

// TokenResult is the answer of the token endpoint.
type TokenResult struct {
	Status int
	Body   TokenBody
	// BasicChallenge asks the adapter to send WWW-Authenticate: Basic (RFC 6749, 5.2).
	BasicChallenge bool
}

func tokenError(status int, code string) TokenResult {
	return TokenResult{Status: status, Body: TokenBody{Error: code}}
}

// Token answers POST /oauth/token (ADR 0001, section 6, steps 7 and 8). invalid_grant is used
// only when the link should end; the bridge's own failures are 5xx.
func (s *Service) Token(ctx context.Context, req TokenRequest) TokenResult {
	ctx, cancel := context.WithTimeout(ctx, core.Duration(s.cfg.Profile.Timeouts.TokenDeadlineMS))
	defer cancel()
	for _, v := range req.Form {
		if len(v) > 1 {
			return tokenError(ports.StatusBadRequest, errInvalidRequest)
		}
	}
	keys, err := s.cfg.Keys.KeySet(ctx)
	if err != nil || !keys.Sealer.CanGrant() || keys.ClientSecrets == nil {
		return tokenError(ports.StatusServiceUnavailable, errServer)
	}
	if r, ok := s.authenticateClient(req, keys.ClientSecrets); !ok {
		return r
	}
	switch req.Form.Get(paramGrantType) {
	case grantCode:
		return s.redeemCode(req.Form, keys.Sealer)
	case grantRefresh:
		return s.refresh(ctx, req.Form, keys.Sealer)
	case "":
		return tokenError(ports.StatusBadRequest, errInvalidRequest)
	}
	return tokenError(ports.StatusBadRequest, errUnsupportedGrant)
}

// authenticateClient checks the client credentials by the profile's method.
func (s *Service) authenticateClient(req TokenRequest, secrets *core.ClientSecrets) (TokenResult, bool) {
	id, secret := req.Form.Get(paramClientID), req.Form.Get(paramClientSecret)
	basic := s.cfg.Profile.Alexa.ClientAuth == core.ClientAuthBasic
	if basic {
		if req.Basic && secret != "" {
			// Two client authentication methods at once (RFC 6749, section 2.3).
			return tokenError(ports.StatusBadRequest, errInvalidRequest), false
		}
		if !req.Basic {
			r := tokenError(ports.StatusUnauthorized, errInvalidClient)
			r.BasicChallenge = true
			return r, false
		}
		if id != "" && id != req.BasicUser {
			return tokenError(ports.StatusBadRequest, errInvalidRequest), false
		}
		id, secret = req.BasicUser, req.BasicSecret
	} else if req.Basic {
		return tokenError(ports.StatusBadRequest, errInvalidRequest), false
	}
	idOK := s.cfg.Profile.ClientIDMatches(id)
	secretOK := secrets.Verify(secret) // always runs, so a wrong id costs the same time
	if !idOK || !secretOK {
		r := tokenError(ports.StatusUnauthorized, errInvalidClient)
		r.BasicChallenge = basic
		return r, false
	}
	return TokenResult{}, true
}

// grantFailure maps an error of opening a code or refresh token: a token that does not open
// or has expired ends the link; a missing ring is the bridge's own failure.
func grantFailure(err error) TokenResult {
	if errors.Is(err, core.ErrWrongPurpose) {
		return tokenError(ports.StatusInternalServerError, errServer)
	}
	return tokenError(ports.StatusBadRequest, errInvalidGrant)
}

// redeemCode handles grant_type=authorization_code: no network call.
func (s *Service) redeemCode(form url.Values, sealer *core.Sealer) TokenResult {
	code, redirectURI, verifier := form.Get(paramCode), form.Get(paramRedirectURI), form.Get(paramCodeVerifier)
	if code == "" || redirectURI == "" || verifier == "" {
		return tokenError(ports.StatusBadRequest, errInvalidRequest)
	}
	now := s.cfg.Clock.Now()
	c, err := sealer.OpenCode(code, now)
	if err != nil {
		return grantFailure(err)
	}
	want, ok := s.cfg.Profile.RedirectURI(c.RedirectIndex)
	if !ok || want != redirectURI || !core.VerifyS256(verifier, c.CodeChallenge) {
		return tokenError(ports.StatusBadRequest, errInvalidGrant)
	}
	if s.cfg.Profile.AddressPolicy().Check(c.Link.Origin) != nil {
		return tokenError(ports.StatusBadRequest, errInvalidGrant)
	}
	return s.issue(sealer, c.Link, now)
}

// refresh handles grant_type=refresh_token (ADR 0001, section 6, step 8, decision Q4).
func (s *Service) refresh(ctx context.Context, form url.Values, sealer *core.Sealer) TokenResult {
	tok := form.Get(paramRefreshToken)
	if tok == "" {
		return tokenError(ports.StatusBadRequest, errInvalidRequest)
	}
	now := s.cfg.Clock.Now()
	g, err := sealer.OpenGrant(core.TypeRefresh, tok, now)
	if err != nil {
		return grantFailure(err)
	}
	if s.cfg.Profile.AddressPolicy().Check(g.Link.Origin) != nil {
		return tokenError(ports.StatusBadRequest, errInvalidGrant)
	}
	budget, cancel := context.WithTimeout(ctx, core.Duration(s.cfg.Profile.Timeouts.RefreshBudgetMS))
	defer cancel()
	timeout := core.Duration(s.cfg.Profile.Timeouts.RefreshBudgetMS)
	var (
		wg       sync.WaitGroup
		who      ports.ServerReply
		whoErr   error
		timeZone string
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		timeZone = s.serverTimeZone(budget, g.Link.Origin, timeout)
	}()
	who, whoErr = s.cfg.Upstream.Call(budget, ports.ServerCall{Method: ports.MethodGet, Origin: g.Link.Origin,
		Path: s.cfg.Profile.ServerPath(core.PathWhoAmI), APIKeyHeader: s.cfg.Profile.Server.APIKeyHeader,
		APIKey: g.Link.APIKey, MaxResponseBytes: maxProbeBytes, Timeout: timeout})
	wg.Wait()
	link := g.Link
	if whoErr == nil {
		switch {
		case who.Status == ports.StatusUnauthorized, who.Status == ports.StatusForbidden:
			// The user revoked the key: the link ends.
			return tokenError(ports.StatusBadRequest, errInvalidGrant)
		case who.Status == ports.StatusOK && timeZone != "":
			link.TimeZone = timeZone
		}
	}
	// A timeout, a network failure or any other status keeps the link (decision Q4): an
	// unreachable server must not end it, and a revoked key is caught at the next request.
	return s.issue(sealer, link, now)
}

// issue seals a new access token and a new refresh token.
func (s *Service) issue(sealer *core.Sealer, link core.Link, now time.Time) TokenResult {
	access, err := sealer.SealGrant(core.TypeAccess, link, now, s.cfg.Random)
	if err != nil {
		return tokenError(ports.StatusInternalServerError, errServer)
	}
	refresh, err := sealer.SealGrant(core.TypeRefresh, link, now, s.cfg.Random)
	if err != nil {
		return tokenError(ports.StatusInternalServerError, errServer)
	}
	return TokenResult{Status: ports.StatusOK, Body: TokenBody{AccessToken: access, TokenType: tokenTypeBearer,
		ExpiresIn: accessExpiresSeconds, RefreshToken: refresh}}
}
