// Package rotator is the application layer of the key rotation tool (ADR 0001, section 11). One
// Run observes the key ids through the ports, asks the pure planner (internal/rotation) what to
// do, reports the plan and, unless it is a dry run, carries it out: a staged key is written once
// and never overwritten, a failed write is undone, and what was written is read back by name.
//
// It keeps no state between runs. Everything it decides on is observed again at the start of
// the next run, so a run that died anywhere is completed or undone by the next one, and two
// runs in a row give the same actions or none.
//
// It imports the standard library, internal/core (the key length), internal/rotation and
// internal/rotationports and nothing else, and it names no provider.
package rotator

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/rotation"
	"github.com/lukislp/voice-bridge/internal/rotationports"
)

// The read-back lists names, and a listing can lag a write that just succeeded by seconds.
// The kid is looked for up to readBackAttempts times, waiting 1, 2, 4 and 8 seconds between
// the attempts (15 seconds in all) before the run reports that it is missing.
const (
	readBackAttempts = 5
	readBackFirstGap = time.Second
)

// Options are the inputs of a run.
type Options struct {
	Force  rotation.Force
	DryRun bool
	Policy rotation.Policy
	// Regions lists the regions the keys live in, primary first. The bridge runs in one.
	Regions []string
}

// Deps are the ports a run uses. In a dry run KeyWriter is a Refusing.
type Deps struct {
	Clock       rotationports.Clock
	Sleeper     rotationports.Sleeper
	Random      io.Reader
	Reporter    rotationports.Reporter
	KeyMetadata rotationports.KeyMetadata
	KeyWriter   rotationports.KeyWriter
}

// Rotator runs the rotation.
type Rotator struct {
	deps Deps
	opts Options
}

// New checks the inputs and returns a Rotator.
func New(deps Deps, opts Options) (*Rotator, error) {
	if deps.Clock == nil || deps.Sleeper == nil || deps.Random == nil || deps.Reporter == nil || deps.KeyMetadata == nil || deps.KeyWriter == nil {
		return nil, errors.New("rotator: a port is missing")
	}
	if err := opts.Policy.Validate(); err != nil {
		return nil, err
	}
	if err := rotation.ValidateRegions(opts.Regions); err != nil {
		return nil, err
	}
	if _, err := rotation.ParseForce(string(opts.Force)); err != nil {
		return nil, err
	}
	return &Rotator{deps: deps, opts: opts}, nil
}

func (r *Rotator) report(sev rotation.Severity, format string, a ...any) {
	r.deps.Reporter.Report(rotation.Finding{Severity: sev, Text: fmt.Sprintf(format, a...)})
}

// Run observes, plans and, unless the run is a dry run, acts. It returns true when the run
// failed or raised an alert, so the caller exits non-zero.
func (r *Rotator) Run(ctx context.Context) (failed bool) {
	now := r.deps.Clock.Now()

	var sets []rotation.KeySet
	for _, t := range rotation.KeyTypes {
		set, err := r.observe(ctx, t)
		if err != nil {
			r.report(rotation.Alert, "%s: the key ids could not be listed (%v)", t, err)
			return true
		}
		sets = append(sets, set)
	}

	plan := rotation.PlanKeys(sets, now, r.opts.Policy, r.opts.Force)
	for _, f := range plan.Findings() {
		r.deps.Reporter.Report(f)
		if f.Severity == rotation.Alert {
			failed = true
		}
	}
	actions := plan.Actions()
	if len(actions) == 0 {
		r.report(rotation.Info, "nothing to do")
		return failed
	}
	for _, a := range actions {
		r.report(rotation.Info, "planned: %s", a)
	}
	if r.opts.DryRun {
		r.report(rotation.Info, "dry run: nothing was changed")
		return failed
	}
	for _, a := range actions {
		if err := r.act(ctx, a); err != nil {
			r.report(rotation.Alert, "%s: %v", a, err)
			// Later actions do not depend on this one, but a failure of the key store is
			// likely to repeat: stop and let the next run observe again.
			return true
		}
		r.report(rotation.Info, "done: %s", a)
	}
	return failed
}

func (r *Rotator) observe(ctx context.Context, t rotation.KeyType) (rotation.KeySet, error) {
	set := rotation.KeySet{Type: t, Regions: slices.Clone(r.opts.Regions), Present: map[string][]string{}}
	for _, region := range r.opts.Regions {
		kids, err := r.deps.KeyMetadata.Kids(ctx, region, t)
		if err != nil {
			return rotation.KeySet{}, err
		}
		set.Present[region] = kids
	}
	return set, nil
}

func (r *Rotator) act(ctx context.Context, a rotation.KeyAction) error {
	switch a.Kind {
	case rotation.StageKid:
		return r.stage(ctx, a)
	case rotation.DeleteKid:
		for _, region := range a.Regions {
			if err := r.deps.KeyWriter.DeleteKey(ctx, region, a.Type, a.Kid); err != nil {
				return fmt.Errorf("delete in %s failed: %w", region, err)
			}
		}
		return nil
	}
	return errors.New("unknown action")
}

// stage writes one fresh key under the new kid in every region, in order. The value exists in
// this function's memory and in the request bodies only. When a write fails, the copies already
// written are deleted again, so the kid is never left in some regions only by this run.
func (r *Rotator) stage(ctx context.Context, a rotation.KeyAction) error {
	raw := make([]byte, core.KeyLen)
	defer wipe(raw)
	if _, err := io.ReadFull(r.deps.Random, raw); err != nil {
		return errors.New("the random source failed")
	}
	text := make([]byte, base64.StdEncoding.EncodedLen(len(raw)))
	defer wipe(text)
	base64.StdEncoding.Encode(text, raw)

	var written []string
	for _, region := range a.Regions {
		if err := r.deps.KeyWriter.PutKey(ctx, region, a.Type, a.Kid, text); err != nil {
			for _, done := range written {
				if undo := r.deps.KeyWriter.DeleteKey(ctx, done, a.Type, a.Kid); undo != nil {
					r.report(rotation.Alert, "%s kid %s: the copy in %s could not be removed after a failed write (%v); delete it by hand", a.Type, a.Kid, done, undo)
				}
			}
			if errors.Is(err, rotationports.ErrKeyExists) {
				return fmt.Errorf("write in %s refused, the kid exists already: %w", region, err)
			}
			return fmt.Errorf("write in %s failed: %w", region, err)
		}
		written = append(written, region)
	}

	// Read the names back: the kid must now exist in every region.
	for _, region := range a.Regions {
		if err := r.readBack(ctx, region, a); err != nil {
			return err
		}
	}
	return nil
}

// readBack looks for the staged kid in one region, with the bounded retry described at
// readBackAttempts. A failed listing ends it at once; only a missing kid is tried again.
func (r *Rotator) readBack(ctx context.Context, region string, a rotation.KeyAction) error {
	gap := readBackFirstGap
	for attempt := 1; ; attempt++ {
		kids, err := r.deps.KeyMetadata.Kids(ctx, region, a.Type)
		if err != nil {
			return fmt.Errorf("the read-back in %s failed: %w", region, err)
		}
		if slices.Contains(kids, a.Kid) {
			return nil
		}
		if attempt == readBackAttempts {
			return fmt.Errorf("the read-back in %s does not list the new kid", region)
		}
		if err := r.deps.Sleeper.Sleep(ctx, gap); err != nil {
			return fmt.Errorf("the read-back in %s was interrupted: %w", region, err)
		}
		gap *= 2
	}
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
