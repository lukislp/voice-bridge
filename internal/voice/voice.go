// Package voice is the application layer of one skill request (ADR 0001, sections 2 and 8):
// verify the request, open the access token, resolve the locale and the time zone, run the
// skill with a server client bound to the link, and render the answer. It imports the
// standard library, the core and the ports only.
package voice

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/core/alexa"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Response size limits of calls a skill makes.
const (
	maxSkillReplyBytes = 256 << 10
	maxSkillPostBytes  = 16 << 10
)

// ErrRejected means the request failed verification (ADR 0001, section 8.2). The adapter
// answers with an error and no skill response.
var ErrRejected = errors.New("voice: request rejected")

// ErrBadPath means a skill asked for a path that is not a valid server path.
var ErrBadPath = errors.New("voice: invalid server path")

// ErrBodyTooLarge means a skill tried to send a body over the limit.
var ErrBodyTooLarge = errors.New("voice: request body too large")

// Config wires a Service.
type Config struct {
	Profile  *core.Profile
	Skill    ports.Skill
	Keys     ports.Keys
	Upstream ports.Upstream
	Clock    ports.Clock
}

// Service handles skill requests. It is safe for concurrent use and keeps no state between
// requests.
type Service struct {
	cfg      Config
	fallback *time.Location
}

// New checks the configuration and builds the service.
func New(cfg Config) (*Service, error) {
	if cfg.Profile == nil || cfg.Skill == nil || cfg.Keys == nil || cfg.Upstream == nil || cfg.Clock == nil {
		return nil, errors.New("voice: incomplete configuration")
	}
	loc, err := time.LoadLocation(cfg.Profile.DefaultTimeZone)
	if err != nil {
		return nil, fmt.Errorf("voice: default time zone: %w", err)
	}
	return &Service{cfg: cfg, fallback: loc}, nil
}

// Handle answers one raw request body with a raw response body. An error wrapping
// ErrRejected means the request was refused; every other outcome is a response.
func (s *Service) Handle(ctx context.Context, body []byte) ([]byte, error) {
	now := s.cfg.Clock.Now()
	env, err := alexa.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRejected, err)
	}
	if err := alexa.Verify(env, s.cfg.Profile.SkillID, now); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRejected, err)
	}
	switch env.Request.Type {
	case alexa.TypeSessionEnded, alexa.TypeException:
		return alexa.RenderEmpty(), nil
	}
	locale := core.ResolveLocale(env.Request.Locale, s.cfg.Profile.Locales.Supported, s.cfg.Profile.Locales.Fallback)
	ctx, cancel := context.WithTimeout(ctx, core.Duration(s.cfg.Profile.Timeouts.RequestBudgetMS))
	defer cancel()
	return alexa.Render(s.answer(ctx, env, locale, now))
}

// answer produces the response of a verified request. A request without a usable link gets
// the link notice, unless the skill answers its intent without the user's server
// (Skill.LinkFree): help, stop and the like then work before the account is linked.
func (s *Service) answer(ctx context.Context, env alexa.Envelope, locale string, now time.Time) alexa.Response {
	req := skillRequest(env, locale, now)
	req.Location = s.fallback
	linkFree := req.Kind == ports.KindIntent && s.cfg.Skill.LinkFree(req.Intent)

	keys, err := s.cfg.Keys.KeySet(ctx)
	if err != nil || !keys.Sealer.CanGrant() {
		if linkFree {
			return s.run(ctx, req, unlinkedServer{})
		}
		return s.notice(locale, ports.NoticeUnavailable, false)
	}
	link, ok := s.openLink(keys, env.AccessToken(), now)
	if !ok {
		if linkFree {
			return s.run(ctx, req, unlinkedServer{})
		}
		return s.notice(locale, ports.NoticeLinkRequired, true)
	}
	req.Linked, req.Location = true, s.location(link.TimeZone)
	return s.run(ctx, req, &boundServer{svc: s, link: link})
}

// skillRequest translates a verified request into the skill's terms, without a link.
func skillRequest(env alexa.Envelope, locale string, now time.Time) ports.SkillRequest {
	req := ports.SkillRequest{Kind: ports.KindLaunch, Locale: locale, Now: now, NewSession: env.NewSession()}
	if env.Request.Type == alexa.TypeIntent {
		req.Kind = ports.KindIntent
		req.Intent = env.Request.Intent.Name
		req.Slots = make(map[string]ports.Slot, len(env.Request.Intent.Slots))
		for name, slot := range env.Request.Intent.Slots {
			id, resolved := slot.Resolved()
			req.Slots[name] = ports.Slot{Value: slot.Value, ResolvedID: id, ResolvedName: resolved}
		}
	}
	return req
}

// openLink opens the access token; ok is false when there is none or it is not valid.
func (s *Service) openLink(keys ports.KeySet, token string, now time.Time) (core.Link, bool) {
	if token == "" {
		return core.Link{}, false
	}
	grant, err := keys.Sealer.OpenGrant(core.TypeAccess, token, now)
	if err != nil {
		return core.Link{}, false
	}
	// The profile may have changed since the token was sealed: its rules apply again.
	if err := s.cfg.Profile.AddressPolicy().Check(grant.Link.Origin); err != nil {
		return core.Link{}, false
	}
	return grant.Link, true
}

// run runs the skill and renders its answer.
func (s *Service) run(ctx context.Context, req ports.SkillRequest, server ports.ServerClient) alexa.Response {
	resp, err := s.runSkill(ctx, req, server)
	if err != nil {
		return s.notice(req.Locale, ports.NoticeUnavailable, false)
	}
	out := alexa.Response{Speech: resp.Speech, Reprompt: resp.Reprompt, EndSession: resp.EndSession}
	if resp.Card != nil {
		out.Card = &alexa.SimpleCard{Title: resp.Card.Title, Content: resp.Card.Content}
	}
	if resp.Outcome == ports.OutcomeLinkRequired {
		out.LinkAccount, out.EndSession, out.Reprompt = true, true, ""
	}
	return out
}

// runSkill runs the skill and turns a panic into an error: a fault in one skill request must
// not take the function down.
func (s *Service) runSkill(ctx context.Context, req ports.SkillRequest, server ports.ServerClient) (resp ports.SkillResponse, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("voice: the skill panicked")
		}
	}()
	return s.cfg.Skill.Handle(ctx, req, server)
}

// notice answers with a skill notice, with the account-linking card when link is set.
func (s *Service) notice(locale string, n ports.Notice, link bool) alexa.Response {
	return alexa.Response{Speech: s.cfg.Skill.Notice(locale, n), LinkAccount: link, EndSession: true}
}

// location loads the server's time zone, or the profile's default.
func (s *Service) location(name string) *time.Location {
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return s.fallback
}

// errNotLinked is the failure of a server call made without an account link.
var errNotLinked = fmt.Errorf("%w: no account link", ports.ErrServerUnreachable)

// unlinkedServer is the ServerClient of a link-free request: it refuses every call, so a
// link-free intent that reached for the server anyway answers "not reachable", never with
// someone's data.
type unlinkedServer struct{}

// Get implements ports.ServerClient.
func (unlinkedServer) Get(context.Context, string, url.Values) (ports.ServerReply, error) {
	return ports.ServerReply{}, errNotLinked
}

// Post implements ports.ServerClient.
func (unlinkedServer) Post(context.Context, string, []byte) (ports.ServerReply, error) {
	return ports.ServerReply{}, errNotLinked
}

// boundServer is the ServerClient of one request: the origin and API key of the opened
// token, the profile's header and timeouts, the guarded upstream.
type boundServer struct {
	svc  *Service
	link core.Link
}

func (b *boundServer) call(ctx context.Context, method, path string, query url.Values, body []byte) (ports.ServerReply, error) {
	if !core.ValidServerPath(path) {
		return ports.ServerReply{}, ErrBadPath
	}
	p := b.svc.cfg.Profile
	return b.svc.cfg.Upstream.Call(ctx, ports.ServerCall{
		Method:           method,
		Origin:           b.link.Origin,
		Path:             path,
		Query:            query,
		APIKeyHeader:     p.Server.APIKeyHeader,
		APIKey:           b.link.APIKey,
		Body:             body,
		MaxResponseBytes: maxSkillReplyBytes,
		Timeout:          core.Duration(p.Timeouts.ServerCallMS),
	})
}

// Get implements ports.ServerClient.
func (b *boundServer) Get(ctx context.Context, path string, query url.Values) (ports.ServerReply, error) {
	return b.call(ctx, ports.MethodGet, path, query, nil)
}

// Post implements ports.ServerClient.
func (b *boundServer) Post(ctx context.Context, path string, jsonBody []byte) (ports.ServerReply, error) {
	if len(jsonBody) > maxSkillPostBytes {
		return ports.ServerReply{}, ErrBodyTooLarge
	}
	return b.call(ctx, ports.MethodPost, path, nil, jsonBody)
}
