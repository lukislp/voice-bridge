// Package rotation is the pure planner of the key rotation tool (ADR 0001, section 11, which
// copies the design of push-relay ADR 0002). It turns what a run observed (the key ids per
// region and key type) and the time into a plan. It reads no clock, does no I/O, holds no key
// value and keeps no state: the same observation and time always give the same plan, which is
// what makes a run safe to repeat.
//
// It imports the standard library and internal/core (the kid rules) and nothing else, and it
// names no provider: the adapters behind internal/rotationports do. Both rules are enforced in
// CI (the depguard rules in .golangci.yml and internal/architecture).
package rotation

import (
	"errors"
	"fmt"
	"time"
)

// KeyType is one of the two key types the tool rotates. The Alexa client secret is not among
// them on purpose: it stays manual (ADR 0001, section 4), and the rotation role has no
// permission on it.
type KeyType string

// The rotated key types, named as in the key store's path.
const (
	Link  KeyType = "link"
	Token KeyType = "token"
)

// KeyTypes lists the rotated key types in a fixed order.
var KeyTypes = []KeyType{Link, Token}

// Force asks a run to rotate one key type now, regardless of the cadence.
type Force string

// The values of Force.
const (
	ForceNone  Force = "none"
	ForceLink  Force = Force(Link)
	ForceToken Force = Force(Token)
)

// ParseForce reads the force input of a run.
func ParseForce(s string) (Force, error) {
	switch f := Force(s); f {
	case ForceNone, ForceLink, ForceToken:
		return f, nil
	case "":
		return ForceNone, nil
	}
	return "", errors.New("force must be one of none, link, token")
}

// Policy holds the times of ADR 0001, section 11. DefaultPolicy returns the accepted values;
// only the lead differs between scheduled runs (72 hours) and manual ones (at least 2 hours).
type Policy struct {
	// Cadence is how old the signing key of a type may get before it is replaced (90 days).
	Cadence time.Duration
	// Lead is how far ahead of its activation a new kid is staged.
	Lead time.Duration
	// RepairWindow: a kid that exists in one region only is deleted and staged afresh when
	// its activation is more than this far away; otherwise the run alerts.
	RepairWindow time.Duration
	// Retire is how long after its successor activated an old kid stays.
	Retire map[KeyType]time.Duration
}

// MinLead is the smallest lead a run accepts (a manual run). It is above the repair window, so
// a kid that a manual run wrote to one region only can still be repaired by the next run
// instead of blocking its key type.
const MinLead = 2 * time.Hour

// ScheduledLead is the lead of a scheduled run. It is far above the refresh interval of the
// functions' key cache (five minutes), so every warm instance knows a new kid long before it
// signs with it.
const ScheduledLead = 72 * time.Hour

const day = 24 * time.Hour

// DefaultPolicy returns the values of ADR 0001, section 4 and section 11, with the scheduled
// lead:
//
//   - link: retired one day after its successor activates (a link state or an authorization
//     code lives minutes);
//   - token: retired 372 days after its successor activates (a refresh token lives 365 days from
//     its last use, plus a 7-day margin for instances that stayed on the old kid).
func DefaultPolicy() Policy {
	return Policy{
		Cadence:      90 * day,
		Lead:         ScheduledLead,
		RepairWindow: time.Hour,
		Retire: map[KeyType]time.Duration{
			Link:  day,
			Token: 372 * day,
		},
	}
}

// Validate refuses a policy that would break an invariant of the ADR.
func (p Policy) Validate() error {
	switch {
	case p.Lead < MinLead:
		return fmt.Errorf("the lead must be at least %s", MinLead)
	case p.Cadence <= p.Lead:
		return errors.New("the cadence must be longer than the lead")
	case p.Lead <= p.RepairWindow:
		return errors.New("the lead must be longer than the repair window")
	case p.RepairWindow <= 0:
		return errors.New("the repair window must be positive")
	}
	for _, t := range KeyTypes {
		if p.Retire[t] <= 0 {
			return fmt.Errorf("the retire time of %s must be positive", t)
		}
	}
	return nil
}

// scheduled reports whether a key type rotates on the cadence. Both do.
func scheduled(KeyType) bool { return true }

// Severity grades a finding.
type Severity int

// The severities. An Alert fails the run, so a person looks at it.
const (
	Info Severity = iota + 1
	Warning
	Alert
)

func (s Severity) String() string {
	switch s {
	case Info:
		return "info"
	case Warning:
		return "warning"
	case Alert:
		return "alert"
	}
	return "unknown"
}

// Finding is one line of a plan or a run. Its text names kids and times only, which are
// public; never a key value.
type Finding struct {
	Severity Severity
	Text     string
}

func info(format string, a ...any) Finding {
	return Finding{Severity: Info, Text: fmt.Sprintf(format, a...)}
}

func alert(format string, a ...any) Finding {
	return Finding{Severity: Alert, Text: fmt.Sprintf(format, a...)}
}

// HasAlert reports whether any finding is an alert.
func HasAlert(fs []Finding) bool {
	for _, f := range fs {
		if f.Severity == Alert {
			return true
		}
	}
	return false
}

// stamp formats a time for a finding.
func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
