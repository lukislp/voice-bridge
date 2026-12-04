package linking

import (
	"context"
	"errors"
	"net/url"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Parameter names of the authorize request (RFC 6749, section 4.1.1; RFC 7636, section 4.3).
const (
	paramResponseType  = "response_type"
	paramClientID      = "client_id"
	paramRedirectURI   = "redirect_uri"
	paramState         = "state"
	paramChallenge     = "code_challenge"
	paramMethod        = "code_challenge_method"
	paramAddress       = "address"
	maxAssistantState  = 2048
	responseTypeCode   = "code"
	errInvalidRequest  = "invalid_request"
	errUnsupportedResp = "unsupported_response_type"
	errAccessDenied    = "access_denied"
)

// singleValued are the parameters that must not repeat.
var singleValued = []string{paramResponseType, paramClientID, paramRedirectURI, paramState, paramChallenge, paramMethod, paramAddress}

// checkParams validates the assistant's parameters (ADR 0001, section 6, step 1). Until the
// client id and the redirect URI are proven, every error is a plain error page: the bridge
// never redirects to an unchecked address. After that, errors go back to the assistant.
func (s *Service) checkParams(q url.Values) (AuthParams, int, *Result) {
	for _, k := range singleValued {
		if len(q[k]) > 1 {
			r := s.errorPage(ports.StatusBadRequest, ProblemBadRequest)
			return AuthParams{}, 0, &r
		}
	}
	p := AuthParams{
		ResponseType: q.Get(paramResponseType), ClientID: q.Get(paramClientID), RedirectURI: q.Get(paramRedirectURI),
		State: q.Get(paramState), CodeChallenge: q.Get(paramChallenge), CodeChallengeMethod: q.Get(paramMethod),
	}
	if !s.cfg.Profile.ClientIDMatches(p.ClientID) {
		r := s.errorPage(ports.StatusBadRequest, ProblemBadRequest)
		return AuthParams{}, 0, &r
	}
	ri, ok := s.cfg.Profile.RedirectIndex(p.RedirectURI)
	if !ok {
		r := s.errorPage(ports.StatusBadRequest, ProblemBadRequest)
		return AuthParams{}, 0, &r
	}
	state := p.State
	if !validState(state) {
		state = ""
	}
	challenge, challengeOK := core.NormalizeChallenge(p.CodeChallenge)
	p.CodeChallenge = challenge
	switch {
	case p.ResponseType != responseTypeCode:
		r := redirect(ports.StatusFound, assistantRedirect(p.RedirectURI, url.Values{"error": {errUnsupportedResp}}, state))
		return AuthParams{}, 0, &r
	case state == "", p.CodeChallengeMethod != core.PKCEMethodS256, !challengeOK:
		r := redirect(ports.StatusFound, assistantRedirect(p.RedirectURI, url.Values{"error": {errInvalidRequest}}, state))
		return AuthParams{}, 0, &r
	}
	return p, ri, nil
}

// validState reports whether the assistant's state can be sealed and echoed.
func validState(s string) bool {
	return len(s) <= maxAssistantState && core.ValidAssistantState(s)
}

// assistantRedirect adds values and the state to one of the profile's redirect URIs, which
// carry no query of their own.
func assistantRedirect(uri string, v url.Values, state string) string {
	if state != "" {
		v.Set(paramState, state)
	}
	return uri + "?" + v.Encode()
}

// Authorize answers GET /oauth/authorize: the address page, or an error.
func (s *Service) Authorize(q url.Values) Result {
	p, _, bad := s.checkParams(q)
	if bad != nil {
		return *bad
	}
	return Result{Kind: ShowAddressPage, Status: ports.StatusOK, Page: Page{DisplayName: s.cfg.Profile.DisplayName, Params: p}}
}

// Source is where a submitted form came from, as the browser stated it (the Origin and
// Sec-Fetch-Site request headers, forwarded by the edge in normalised form).
type Source struct {
	Origin    string
	FetchSite string
}

// Submit answers POST /oauth/authorize (ADR 0001, section 6, steps 3 and 4): it re-validates
// the assistant's parameters, normalises and checks the address, probes the server and sends
// the browser to the server's connect page.
func (s *Service) Submit(ctx context.Context, form url.Values, src Source) Result {
	// Only the link page itself may post the form: a foreign page that submits it for a visitor
	// would get the binding cookie set in the visitor's browser. Refused before anything else, so
	// no cookie, no probe and no key load follow.
	if !core.SameOriginSubmit(s.cfg.Profile.LinkHost, src.Origin, src.FetchSite) {
		return s.errorPage(ports.StatusForbidden, ProblemBadRequest)
	}
	// One deadline for the whole submit, key load and both probes: the function answers with its
	// own page before the platform cuts it off.
	ctx, cancel := context.WithTimeout(ctx, core.Duration(s.cfg.Profile.Timeouts.LinkBudgetMS))
	defer cancel()
	p, ri, bad := s.checkParams(form)
	if bad != nil {
		return *bad
	}
	page := Page{DisplayName: s.cfg.Profile.DisplayName, Params: p, Address: form.Get(paramAddress)}
	again := func(status int, problem Problem, reason core.AddressReason) Result {
		page.Problem, page.AddressReason = problem, reason
		return Result{Kind: ShowAddressPage, Status: status, Page: page}
	}
	origin, err := core.NormalizeAddress(page.Address, s.cfg.Profile.AddressPolicy())
	if err != nil {
		var ae *core.AddressError
		reason := core.AddressHostSyntax
		if errors.As(err, &ae) {
			reason = ae.Reason
		}
		return again(ports.StatusBadRequest, ProblemAddress, reason)
	}
	page.Address = origin.String()
	keys, err := s.cfg.Keys.KeySet(ctx)
	if err != nil || !keys.Sealer.CanLink() {
		return s.errorPage(ports.StatusServiceUnavailable, ProblemUnavailable)
	}
	if problem, reason := s.probe(ctx, origin); problem != ProblemNone {
		return again(ports.StatusBadGateway, problem, reason)
	}
	now := s.cfg.Clock.Now()
	cookie, binding, err := core.NewBrowserBinding(s.cfg.Random)
	if err != nil {
		return s.errorPage(ports.StatusServiceUnavailable, ProblemUnavailable)
	}
	token, st, err := keys.Sealer.SealLinkState(core.LinkState{AssistantState: p.State, RedirectIndex: ri,
		CodeChallenge: p.CodeChallenge, Origin: origin, BrowserBinding: binding}, now, s.cfg.Random)
	if err != nil {
		return s.errorPage(ports.StatusServiceUnavailable, ProblemUnavailable)
	}
	verifier, err := keys.Sealer.ServerVerifier(st)
	if err != nil {
		return s.errorPage(ports.StatusServiceUnavailable, ProblemUnavailable)
	}
	q := url.Values{
		paramRedirectURI: {s.cfg.Profile.CallbackURL()},
		paramState:       {token},
		paramChallenge:   {core.S256(verifier)},
		paramMethod:      {core.PKCEMethodS256},
	}
	r := redirect(ports.StatusSeeOther, origin.String()+s.cfg.Profile.ServerPath(core.PathConnect)+"?"+q.Encode())
	r.SetBindCookie = cookie
	return r
}

// probe checks that a server of the contract answers and that its built-in client is
// enabled (ADR 0001, section 6, step 3).
func (s *Service) probe(ctx context.Context, origin core.Origin) (Problem, core.AddressReason) {
	timeout := core.Duration(s.cfg.Profile.Timeouts.ServerCallMS)
	reply, err := s.cfg.Upstream.Call(ctx, ports.ServerCall{Method: ports.MethodGet, Origin: origin,
		Path: s.cfg.Profile.ServerPath(core.PathVersion), MaxResponseBytes: maxProbeBytes, Timeout: timeout})
	if err != nil {
		return unreachable(err)
	}
	if _, perr := core.ParseVersionReply(reply.Body); reply.Status != ports.StatusOK || perr != nil {
		return ProblemNotAServer, ""
	}
	reply, err = s.cfg.Upstream.Call(ctx, ports.ServerCall{Method: ports.MethodGet, Origin: origin,
		Path: s.cfg.Profile.ServerPath(core.PathClientInfo), MaxResponseBytes: maxProbeBytes, Timeout: timeout})
	switch {
	case err != nil:
		return unreachable(err)
	case reply.Status == ports.StatusOK:
		return ProblemNone, ""
	case reply.Status == ports.StatusNotFound, reply.Status == ports.StatusForbidden, reply.Status == ports.StatusUnauthorized:
		return ProblemDisabled, ""
	}
	return ProblemNotAServer, ""
}

func unreachable(err error) (Problem, core.AddressReason) {
	if errors.Is(err, ports.ErrAddressRefused) {
		return ProblemAddress, core.AddressNotPublic
	}
	return ProblemUnreachable, ""
}
