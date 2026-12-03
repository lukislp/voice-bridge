// Package linking is the application layer of account linking (ADR 0001, section 6): the
// authorize page and its address check, the callback from the user's server, and the token
// endpoint. It is plain OAuth 2.0 (RFC 6749, RFC 7636) toward the assistant and the link.v1
// contract toward the user's server. It knows no HTTP server and renders no HTML: the HTTP
// adapter turns its results into responses. It imports the standard library, the core and
// the ports only.
package linking

import (
	"errors"
	"io"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
)

// Probe and API answer caps (ADR 0001, section 7).
const (
	maxProbeBytes    = 4 << 10
	maxExchangeBytes = 4 << 10
)

// Config wires a Service.
type Config struct {
	Profile  *core.Profile
	Keys     ports.Keys
	Upstream ports.Upstream
	Clock    ports.Clock
	// Random is the source of nonces (crypto/rand.Reader in production).
	Random io.Reader
}

// Service runs the linking use cases. It keeps no state between requests and is safe for
// concurrent use.
type Service struct {
	cfg Config
}

// New checks the configuration and builds the service.
func New(cfg Config) (*Service, error) {
	if cfg.Profile == nil || cfg.Keys == nil || cfg.Upstream == nil || cfg.Clock == nil || cfg.Random == nil {
		return nil, errors.New("linking: incomplete configuration")
	}
	return &Service{cfg: cfg}, nil
}

// ResultKind says how the HTTP adapter answers.
type ResultKind int

// The kinds of a page result.
const (
	// ShowAddressPage renders the address page.
	ShowAddressPage ResultKind = iota + 1
	// ShowErrorPage renders an error page that leads nowhere (or to a retry link).
	ShowErrorPage
	// Redirect answers with a redirect to Location.
	Redirect
)

// Problem names what went wrong, so the page can say it in the user's language.
type Problem string

// The problems of the pages.
const (
	ProblemNone Problem = ""
	// ProblemBadRequest: the assistant's parameters are invalid; nothing can be done here.
	ProblemBadRequest Problem = "bad_request"
	// ProblemAddress: the typed address is refused; Page.AddressReason says why.
	ProblemAddress Problem = "address"
	// ProblemUnreachable: the server did not answer.
	ProblemUnreachable Problem = "unreachable"
	// ProblemNotAServer: something answered, but not a server of the contract.
	ProblemNotAServer Problem = "not_a_server"
	// ProblemDisabled: the server has voice assistants switched off.
	ProblemDisabled Problem = "disabled"
	// ProblemExpired: the linking took too long or the state is not ours.
	ProblemExpired Problem = "expired"
	// ProblemServerFailed: the server refused or failed the exchange.
	ProblemServerFailed Problem = "server_failed"
	// ProblemUnavailable: the bridge cannot serve right now (keys).
	ProblemUnavailable Problem = "unavailable"
	// ProblemOtherBrowser: the callback came without the binding cookie of the browser that
	// started linking, or with another one. Linking must start again on this device.
	ProblemOtherBrowser Problem = "other_browser"
)

// AuthParams are the assistant's authorize parameters, carried as hidden fields.
type AuthParams struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
}

// Page is what the HTTP adapter renders.
type Page struct {
	// DisplayName is the app's name.
	DisplayName string
	// Params are the hidden fields of the address form.
	Params AuthParams
	// Address is what the user typed, to fill the field again.
	Address string
	// Problem and AddressReason describe an error.
	Problem       Problem
	AddressReason core.AddressReason
	// RetryURL, when set, restarts linking.
	RetryURL string
}

// Result is the answer of the authorize and callback use cases.
type Result struct {
	Kind     ResultKind
	Status   int
	Location string
	Page     Page
	// SetBindCookie, when set, is the value of the browser binding cookie to set.
	SetBindCookie string
	// ClearBindCookie asks to delete the browser binding cookie.
	ClearBindCookie bool
}

func (s *Service) errorPage(status int, p Problem) Result {
	return Result{Kind: ShowErrorPage, Status: status, Page: Page{DisplayName: s.cfg.Profile.DisplayName, Problem: p}}
}

func redirect(status int, location string) Result {
	return Result{Kind: Redirect, Status: status, Location: location}
}
