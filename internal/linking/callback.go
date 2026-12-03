package linking

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Callback parameters from the user's server.
const (
	paramAssertion = "assertion"
	paramError     = "error"
	paramCode      = "code"
)

// Callback answers GET /oauth/callback (ADR 0001, section 6, step 6): it opens the state,
// exchanges the assertion for the user id and a new API key, reads the server's time zone,
// seals an authorization code and sends the browser back to the assistant.
func (s *Service) Callback(ctx context.Context, q url.Values) Result {
	keys, err := s.cfg.Keys.KeySet(ctx)
	if err != nil || !keys.Sealer.CanLink() {
		return s.errorPage(http.StatusServiceUnavailable, ProblemUnavailable)
	}
	for _, k := range []string{paramState, paramAssertion, paramError} {
		if len(q[k]) > 1 {
			return s.errorPage(http.StatusBadRequest, ProblemBadRequest)
		}
	}
	now := s.cfg.Clock.Now()
	st, err := keys.Sealer.OpenLinkState(q.Get(paramState), now)
	if err != nil {
		return s.errorPage(http.StatusBadRequest, ProblemExpired)
	}
	redirectURI, ok := s.cfg.Profile.RedirectURI(st.RedirectIndex)
	if !ok || s.cfg.Profile.AddressPolicy().Check(st.Origin) != nil {
		return s.errorPage(http.StatusBadRequest, ProblemExpired)
	}
	if q.Get(paramError) != "" {
		// The user refused on their server (or the server refused the client).
		return redirect(http.StatusFound, assistantRedirect(redirectURI, url.Values{"error": {errAccessDenied}}, st.AssistantState))
	}
	failed := func() Result {
		r := s.errorPage(http.StatusBadGateway, ProblemServerFailed)
		r.Page.RetryURL = s.retryURL(st, redirectURI)
		return r
	}
	assertion := q.Get(paramAssertion)
	verifier, err := keys.Sealer.ServerVerifier(st)
	if err != nil || !core.ValidAssertion(assertion) {
		return failed()
	}
	body, err := core.ExchangeRequestBody(s.cfg.Profile.Server.ClientID, assertion, verifier)
	if err != nil {
		return failed()
	}
	var (
		wg       sync.WaitGroup
		exchange ports.ServerReply
		exErr    error
		timeZone string
	)
	timeout := core.Duration(s.cfg.Profile.Timeouts.ServerCallMS)
	wg.Add(1)
	go func() {
		defer wg.Done()
		timeZone = s.serverTimeZone(ctx, st.Origin, timeout)
	}()
	exchange, exErr = s.cfg.Upstream.Call(ctx, ports.ServerCall{Method: http.MethodPost, Origin: st.Origin,
		Path: s.cfg.Profile.ServerPath(core.PathExchange), Body: body, MaxResponseBytes: maxExchangeBytes, Timeout: timeout})
	wg.Wait()
	if exErr != nil || exchange.Status != http.StatusOK {
		return failed()
	}
	reply, err := core.ParseExchangeReply(exchange.Body)
	if err != nil {
		return failed()
	}
	link := core.Link{APIKey: reply.APIKey, Origin: st.Origin, UserID: reply.UserID, TimeZone: timeZone}
	code, err := keys.Sealer.SealCode(link, st.CodeChallenge, st.RedirectIndex, now, s.cfg.Random)
	if err != nil {
		return failed()
	}
	return redirect(http.StatusFound, assistantRedirect(redirectURI, url.Values{paramCode: {code}}, st.AssistantState))
}

// serverTimeZone reads the time zone from the server's version document, or "" when the
// server does not report one or cannot be reached.
func (s *Service) serverTimeZone(ctx context.Context, origin core.Origin, timeout time.Duration) string {
	reply, err := s.cfg.Upstream.Call(ctx, ports.ServerCall{Method: http.MethodGet, Origin: origin,
		Path: s.cfg.Profile.ServerPath(core.PathVersion), MaxResponseBytes: maxProbeBytes, Timeout: timeout})
	if err != nil || reply.Status != http.StatusOK {
		return ""
	}
	v, err := core.ParseVersionReply(reply.Body)
	if err != nil {
		return ""
	}
	return v.TimeZone
}

// retryURL rebuilds the authorize request of the assistant, so the user can start again.
func (s *Service) retryURL(st core.LinkState, redirectURI string) string {
	q := url.Values{
		paramResponseType: {responseTypeCode},
		paramClientID:     {s.cfg.Profile.Alexa.ClientID},
		paramRedirectURI:  {redirectURI},
		paramState:        {st.AssistantState},
		paramChallenge:    {st.CodeChallenge},
		paramMethod:       {core.PKCEMethodS256},
	}
	return "/oauth/authorize?" + q.Encode()
}
