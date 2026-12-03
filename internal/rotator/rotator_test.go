package rotator

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/rotation"
	"github.com/lukislp/voice-bridge/internal/rotationports"
)

const region = "eu-west-1"

var now = time.Date(2027, 3, 1, 3, 17, 0, 0, time.UTC)

// sleeper records the waits instead of waiting. err, when set, is what Sleep returns.
type sleeper struct {
	waits []time.Duration
	err   error
}

func (s *sleeper) Sleep(_ context.Context, d time.Duration) error {
	s.waits = append(s.waits, d)
	return s.err
}

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

// store is an in-memory key store that records every call and, like Parameter Store, never
// overwrites.
type store struct {
	mu     sync.Mutex
	kids   map[rotation.KeyType][]string
	values map[string][]byte
	calls  []string
	// failPut makes PutKey fail for the given kid.
	failPut map[string]error
	// failDelete makes DeleteKey fail.
	failDelete error
	// failList makes Kids fail.
	failList error
	// hidePut makes PutKey succeed without storing (the read-back must notice).
	hidePut bool
}

func newStore() *store {
	return &store{kids: map[rotation.KeyType][]string{}, values: map[string][]byte{}, failPut: map[string]error{}}
}

func (s *store) with(t rotation.KeyType, kids ...string) *store {
	s.kids[t] = append(s.kids[t], kids...)
	return s
}

func (s *store) Kids(_ context.Context, r string, t rotation.KeyType) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "Kids "+r+" "+string(t))
	if s.failList != nil {
		return nil, s.failList
	}
	return slices.Clone(s.kids[t]), nil
}

func (s *store) PutKey(_ context.Context, r string, t rotation.KeyType, kid string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "PutKey "+r+" "+string(t)+" "+kid)
	if err := s.failPut[kid]; err != nil {
		return err
	}
	if slices.Contains(s.kids[t], kid) {
		return rotationports.ErrKeyExists
	}
	if !s.hidePut {
		s.kids[t] = append(s.kids[t], kid)
	}
	s.values[string(t)+"/"+kid] = bytes.Clone(value)
	return nil
}

func (s *store) DeleteKey(_ context.Context, r string, t rotation.KeyType, kid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "DeleteKey "+r+" "+string(t)+" "+kid)
	if s.failDelete != nil {
		return s.failDelete
	}
	s.kids[t] = slices.DeleteFunc(s.kids[t], func(k string) bool { return k == kid })
	return nil
}

func (s *store) writes() []string {
	var out []string
	for _, c := range s.calls {
		if strings.HasPrefix(c, "PutKey") || strings.HasPrefix(c, "DeleteKey") {
			out = append(out, c)
		}
	}
	return out
}

type recorder struct{ findings []rotation.Finding }

func (r *recorder) Report(f rotation.Finding) { r.findings = append(r.findings, f) }

func (r *recorder) text() string {
	var b strings.Builder
	for _, f := range r.findings {
		b.WriteString(f.Severity.String() + ": " + f.Text + "\n")
	}
	return b.String()
}

// counter is a deterministic random source.
type counter struct{ n byte }

func (c *counter) Read(p []byte) (int, error) {
	for i := range p {
		c.n++
		p[i] = c.n
	}
	return len(p), nil
}

type failingRandom struct{}

func (failingRandom) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func kidAt(at time.Time) string { return at.UTC().Format("2006010215") + "-1" }

func newRotator(t *testing.T, st *store, w rotationports.KeyWriter, rec *recorder, o Options) *Rotator {
	t.Helper()
	if o.Policy.Cadence == 0 {
		o.Policy = rotation.DefaultPolicy()
	}
	if o.Regions == nil {
		o.Regions = []string{region}
	}
	if o.Force == "" {
		o.Force = rotation.ForceNone
	}
	r, err := New(Deps{Clock: fixedClock{now}, Sleeper: &sleeper{}, Random: &counter{}, Reporter: rec, KeyMetadata: st, KeyWriter: w}, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const day = 24 * time.Hour

func dueStore() *store {
	return newStore().
		with(rotation.Link, kidAt(now.Add(-88*day))).
		with(rotation.Token, kidAt(now.Add(-88*day)))
}

func TestDryRunWritesNothing(t *testing.T) {
	st, rec, refusing := dueStore(), &recorder{}, &Refusing{}
	failed := newRotator(t, st, refusing, rec, Options{DryRun: true}).Run(t.Context())
	if failed {
		t.Fatalf("a dry run of a healthy state failed:\n%s", rec.text())
	}
	if len(st.writes()) != 0 || len(refusing.Calls()) != 0 {
		t.Errorf("a dry run wrote: %v %v", st.writes(), refusing.Calls())
	}
	out := rec.text()
	for _, want := range []string{"planned: stage link kid 2027030404-1", "planned: stage token kid 2027030404-1", "dry run: nothing was changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

// TestRefusingCannotMutate: even if a run's own dry-run check were wrong, the writer of a dry
// run refuses.
func TestRefusingCannotMutate(t *testing.T) {
	st, rec := dueStore(), &recorder{}
	r := newRotator(t, st, &Refusing{}, rec, Options{DryRun: false})
	if !r.Run(t.Context()) {
		t.Fatal("a run with a refusing writer must fail")
	}
	if len(st.writes()) != 0 {
		t.Errorf("wrote through the refusing writer: %v", st.writes())
	}
	var refusing Refusing
	if err := refusing.PutKey(t.Context(), region, rotation.Link, "k", nil); !errors.Is(err, ErrDryRun) {
		t.Errorf("PutKey: %v", err)
	}
	if err := refusing.DeleteKey(t.Context(), region, rotation.Link, "k"); !errors.Is(err, ErrDryRun) {
		t.Errorf("DeleteKey: %v", err)
	}
	if got := refusing.Calls(); !slices.Equal(got, []string{"PutKey", "DeleteKey"}) {
		t.Errorf("calls = %v", got)
	}
}

func TestStageWritesAFreshKeyOfTheRightShape(t *testing.T) {
	st, rec := dueStore(), &recorder{}
	if newRotator(t, st, st, rec, Options{}).Run(t.Context()) {
		t.Fatalf("failed:\n%s", rec.text())
	}
	for _, typ := range rotation.KeyTypes {
		v := st.values[string(typ)+"/2027030404-1"]
		raw, err := base64.StdEncoding.Strict().DecodeString(string(v))
		if err != nil || len(raw) != 32 || len(v) != 44 {
			t.Fatalf("%s: stored value is not the base64 of 32 bytes (len %d, err %v)", typ, len(v), err)
		}
	}
	// Two types, two different keys: each stage draws its own bytes.
	if bytes.Equal(st.values["link/2027030404-1"], st.values["token/2027030404-1"]) {
		t.Error("the link and the token key are the same")
	}
	// The report names kids and times only: never a value.
	for k, v := range st.values {
		if strings.Contains(rec.text(), string(v)) {
			t.Errorf("the report contains the value of %s", k)
		}
	}
}

func TestSecondRunAfterTheFirstChangesNothing(t *testing.T) {
	st := dueStore()
	if newRotator(t, st, st, &recorder{}, Options{}).Run(t.Context()) {
		t.Fatal("first run failed")
	}
	before := len(st.writes())
	rec := &recorder{}
	if newRotator(t, st, st, rec, Options{}).Run(t.Context()) {
		t.Fatalf("second run failed:\n%s", rec.text())
	}
	if len(st.writes()) != before {
		t.Errorf("the second run wrote: %v", st.writes()[before:])
	}
}

func TestRetireDeletesTheOldKid(t *testing.T) {
	old, cur := kidAt(now.Add(-500*day)), kidAt(now.Add(-373*day))
	st := newStore().with(rotation.Token, old, cur).with(rotation.Link, kidAt(now.Add(-10*day)))
	rec := &recorder{}
	if newRotator(t, st, st, rec, Options{}).Run(t.Context()) {
		t.Fatalf("failed:\n%s", rec.text())
	}
	if slices.Contains(st.kids[rotation.Token], old) || !slices.Contains(st.kids[rotation.Token], cur) {
		t.Errorf("token kids = %v", st.kids[rotation.Token])
	}
}

func TestFailedWriteIsReportedAndStopsTheRun(t *testing.T) {
	st := dueStore()
	st.failPut["2027030404-1"] = errors.New("denied")
	rec := &recorder{}
	if !newRotator(t, st, st, rec, Options{}).Run(t.Context()) {
		t.Fatal("a failed write must fail the run")
	}
	if !strings.Contains(rec.text(), "alert: stage link kid") || !strings.Contains(rec.text(), "denied") {
		t.Errorf("report:\n%s", rec.text())
	}
	// Stopped after the first failure: the token key was not touched.
	for _, c := range st.writes() {
		if strings.Contains(c, "token") {
			t.Errorf("went on after a failure: %v", st.writes())
		}
	}
}

func TestExistingKidIsNeverOverwritten(t *testing.T) {
	st := dueStore().with(rotation.Link, "2027030404-1") // appears between observe and write: simulate by a hidden pre-existing kid
	// The planner sees the kid and picks the next serial; force a collision by hiding it from Kids.
	rec := &recorder{}
	hidden := &hidingStore{store: st, hide: "link/2027030404-1"}
	r, err := New(Deps{Clock: fixedClock{now}, Sleeper: &sleeper{}, Random: &counter{}, Reporter: rec, KeyMetadata: hidden, KeyWriter: st},
		Options{Policy: rotation.DefaultPolicy(), Regions: []string{region}, Force: rotation.ForceNone})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Run(t.Context()) {
		t.Fatalf("a collision must fail the run:\n%s", rec.text())
	}
	if !strings.Contains(rec.text(), "exists already") {
		t.Errorf("report:\n%s", rec.text())
	}
	if _, wrote := st.values["link/2027030404-1"]; wrote {
		t.Error("an existing kid was overwritten")
	}
}

// hidingStore hides one kid from the listing.
type hidingStore struct {
	*store
	hide string
}

func (h *hidingStore) Kids(ctx context.Context, r string, t rotation.KeyType) ([]string, error) {
	kids, err := h.store.Kids(ctx, r, t)
	typ, kid, _ := strings.Cut(h.hide, "/")
	if string(t) == typ {
		kids = slices.DeleteFunc(kids, func(k string) bool { return k == kid })
	}
	return kids, err
}

func TestSecondRegionFailureUndoesTheFirst(t *testing.T) {
	st := newStore().with(rotation.Link, kidAt(now.Add(-10*day))).with(rotation.Token, kidAt(now.Add(-88*day)))
	two := &regionStore{store: st, failIn: "eu-central-1"}
	rec := &recorder{}
	r, err := New(Deps{Clock: fixedClock{now}, Sleeper: &sleeper{}, Random: &counter{}, Reporter: rec, KeyMetadata: two, KeyWriter: two},
		Options{Policy: rotation.DefaultPolicy(), Regions: []string{"eu-west-1", "eu-central-1"}, Force: rotation.ForceNone})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Run(t.Context()) {
		t.Fatalf("failed run expected:\n%s", rec.text())
	}
	if len(two.puts["eu-west-1"]) != 1 || len(two.deletes["eu-west-1"]) != 1 {
		t.Errorf("the first region's copy was not undone: puts %v deletes %v", two.puts, two.deletes)
	}
}

// regionStore keeps the same kids in every region and fails PutKey in one.
type regionStore struct {
	*store
	failIn  string
	puts    map[string][]string
	deletes map[string][]string
}

func (r *regionStore) PutKey(ctx context.Context, region string, t rotation.KeyType, kid string, v []byte) error {
	if r.puts == nil {
		r.puts, r.deletes = map[string][]string{}, map[string][]string{}
	}
	if region == r.failIn {
		return errors.New("denied")
	}
	r.puts[region] = append(r.puts[region], kid)
	return nil
}

func (r *regionStore) DeleteKey(_ context.Context, region string, _ rotation.KeyType, kid string) error {
	if r.puts == nil {
		r.puts, r.deletes = map[string][]string{}, map[string][]string{}
	}
	r.deletes[region] = append(r.deletes[region], kid)
	return nil
}

func TestUndoFailureIsAnAlert(t *testing.T) {
	st := newStore().with(rotation.Link, kidAt(now.Add(-10*day))).with(rotation.Token, kidAt(now.Add(-88*day)))
	two := &regionStore{store: st, failIn: "eu-central-1"}
	rec := &recorder{}
	r, _ := New(Deps{Clock: fixedClock{now}, Sleeper: &sleeper{}, Random: &counter{}, Reporter: rec, KeyMetadata: two, KeyWriter: &failingDelete{two}},
		Options{Policy: rotation.DefaultPolicy(), Regions: []string{"eu-west-1", "eu-central-1"}, Force: rotation.ForceNone})
	if !r.Run(t.Context()) || !strings.Contains(rec.text(), "delete it by hand") {
		t.Errorf("report:\n%s", rec.text())
	}
}

type failingDelete struct{ *regionStore }

func (f *failingDelete) DeleteKey(context.Context, string, rotation.KeyType, string) error {
	return errors.New("denied")
}

func TestReadBackMustSeeTheKid(t *testing.T) {
	st := dueStore()
	st.hidePut = true
	rec := &recorder{}
	if !newRotator(t, st, st, rec, Options{}).Run(t.Context()) || !strings.Contains(rec.text(), "read-back") {
		t.Errorf("report:\n%s", rec.text())
	}
}

// lagStore lists a staged kid only after lag listings that followed the write, like a
// DescribeParameters that trails a fresh PutParameter.
type lagStore struct {
	*store
	lag, seen int
	staged    string
}

func (l *lagStore) PutKey(ctx context.Context, r string, t rotation.KeyType, kid string, v []byte) error {
	l.staged = kid
	return l.store.PutKey(ctx, r, t, kid, v)
}

func (l *lagStore) Kids(ctx context.Context, r string, t rotation.KeyType) ([]string, error) {
	kids, err := l.store.Kids(ctx, r, t)
	if l.staged == "" {
		return kids, err
	}
	l.seen++
	if l.seen <= l.lag {
		kids = slices.DeleteFunc(kids, func(k string) bool { return k == l.staged })
	}
	return kids, err
}

// failAfterWrite fails every listing once a key was staged.
type failAfterWrite struct{ *lagStore }

func (f *failAfterWrite) Kids(ctx context.Context, r string, t rotation.KeyType) ([]string, error) {
	if f.staged != "" {
		return nil, errors.New("throttled")
	}
	return f.lagStore.Kids(ctx, r, t)
}

func readBackRotator(t *testing.T, lag int, sl *sleeper, rec *recorder, wrap func(*lagStore) rotationports.KeyMetadata) (*Rotator, *lagStore) {
	t.Helper()
	l := &lagStore{store: dueStore(), lag: lag}
	var meta rotationports.KeyMetadata = l
	if wrap != nil {
		meta = wrap(l)
	}
	r, err := New(Deps{Clock: fixedClock{now}, Sleeper: sl, Random: &counter{}, Reporter: rec, KeyMetadata: meta, KeyWriter: l},
		Options{Policy: rotation.DefaultPolicy(), Regions: []string{region}, Force: rotation.ForceLink})
	if err != nil {
		t.Fatal(err)
	}
	return r, l
}

func TestReadBackSucceedsWhenTheKidAppearsOnTheThirdTry(t *testing.T) {
	sl, rec := &sleeper{}, &recorder{}
	r, _ := readBackRotator(t, 2, sl, rec, nil)
	if r.Run(t.Context()) {
		t.Errorf("a listing that caught up failed the run:\n%s", rec.text())
	}
	if want := []time.Duration{time.Second, 2 * time.Second}; !slices.Equal(sl.waits, want) {
		t.Errorf("waits = %v, want %v", sl.waits, want)
	}
}

func TestReadBackStillFailsAfterTheLastTry(t *testing.T) {
	sl, rec := &sleeper{}, &recorder{}
	r, l := readBackRotator(t, 100, sl, rec, nil)
	if !r.Run(t.Context()) || !strings.Contains(rec.text(), "the read-back in eu-west-1 does not list the new kid") {
		t.Errorf("report:\n%s", rec.text())
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}; !slices.Equal(sl.waits, want) {
		t.Errorf("waits = %v, want %v", sl.waits, want)
	}
	if l.seen != readBackAttempts {
		t.Errorf("listings after the write = %d, want %d", l.seen, readBackAttempts)
	}
}

func TestReadBackTotalWaitStaysUnderTwentySeconds(t *testing.T) {
	var total time.Duration
	gap := readBackFirstGap
	for range readBackAttempts - 1 {
		total += gap
		gap *= 2
	}
	if total >= 20*time.Second {
		t.Errorf("total wait = %v", total)
	}
}

func TestReadBackStopsWhenTheWaitIsInterrupted(t *testing.T) {
	sl, rec := &sleeper{err: context.Canceled}, &recorder{}
	r, _ := readBackRotator(t, 100, sl, rec, nil)
	if !r.Run(t.Context()) || !strings.Contains(rec.text(), "interrupted") || len(sl.waits) != 1 {
		t.Errorf("waits %v, report:\n%s", sl.waits, rec.text())
	}
}

func TestReadBackListFailureIsNotRetried(t *testing.T) {
	sl, rec := &sleeper{}, &recorder{}
	r, _ := readBackRotator(t, 0, sl, rec, func(l *lagStore) rotationports.KeyMetadata { return &failAfterWrite{l} })
	if !r.Run(t.Context()) || !strings.Contains(rec.text(), "read-back in eu-west-1 failed") || len(sl.waits) != 0 {
		t.Errorf("waits %v, report:\n%s", sl.waits, rec.text())
	}
}

func TestDryRunNeverSleeps(t *testing.T) {
	sl, rec := &sleeper{}, &recorder{}
	r, err := New(Deps{Clock: fixedClock{now}, Sleeper: sl, Random: &counter{}, Reporter: rec, KeyMetadata: dueStore(), KeyWriter: &Refusing{}},
		Options{Policy: rotation.DefaultPolicy(), Regions: []string{region}, Force: rotation.ForceNone, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run(t.Context()) || len(sl.waits) != 0 {
		t.Errorf("waits %v, report:\n%s", sl.waits, rec.text())
	}
}

func TestListFailureFailsBeforeAnyWrite(t *testing.T) {
	st := dueStore()
	st.failList = errors.New("throttled")
	rec := &recorder{}
	if !newRotator(t, st, st, rec, Options{}).Run(t.Context()) || len(st.writes()) != 0 {
		t.Errorf("writes %v\n%s", st.writes(), rec.text())
	}
}

func TestPlannerAlertFailsTheRunButNothingIsWritten(t *testing.T) {
	// A kid that starts like a date but is none: the planner alerts and plans nothing for it.
	st := newStore().with(rotation.Link, kidAt(now.Add(-10*day))).with(rotation.Token, "2027023099-1")
	rec := &recorder{}
	if !newRotator(t, st, st, rec, Options{}).Run(t.Context()) {
		t.Fatalf("an alert must fail the run:\n%s", rec.text())
	}
	if len(st.writes()) != 0 {
		t.Errorf("wrote: %v", st.writes())
	}
}

func TestForceStagesOneType(t *testing.T) {
	st := newStore().with(rotation.Link, kidAt(now.Add(-10*day))).with(rotation.Token, kidAt(now.Add(-10*day)))
	rec := &recorder{}
	if newRotator(t, st, st, rec, Options{Force: rotation.ForceToken}).Run(t.Context()) {
		t.Fatalf("failed:\n%s", rec.text())
	}
	if len(st.kids[rotation.Token]) != 2 || len(st.kids[rotation.Link]) != 1 {
		t.Errorf("kids = %v", st.kids)
	}
}

func TestRandomFailureWritesNothing(t *testing.T) {
	st, rec := dueStore(), &recorder{}
	r, _ := New(Deps{Clock: fixedClock{now}, Sleeper: &sleeper{}, Random: failingRandom{}, Reporter: rec, KeyMetadata: st, KeyWriter: st},
		Options{Policy: rotation.DefaultPolicy(), Regions: []string{region}, Force: rotation.ForceNone})
	if !r.Run(t.Context()) || len(st.writes()) != 0 {
		t.Errorf("writes %v\n%s", st.writes(), rec.text())
	}
	if !strings.Contains(rec.text(), "random source failed") {
		t.Errorf("report:\n%s", rec.text())
	}
}
func TestNewRefusesBadInputs(t *testing.T) {
	st, rec := newStore(), &recorder{}
	good := Deps{Clock: fixedClock{now}, Sleeper: &sleeper{}, Random: &counter{}, Reporter: rec, KeyMetadata: st, KeyWriter: st}
	ok := Options{Policy: rotation.DefaultPolicy(), Regions: []string{region}, Force: rotation.ForceNone}
	if _, err := New(good, ok); err != nil {
		t.Fatal(err)
	}
	noWriter := good
	noWriter.KeyWriter = nil
	if _, err := New(noWriter, ok); err == nil {
		t.Error("a missing port is accepted")
	}
	badPolicy := ok
	badPolicy.Policy.Lead = time.Hour
	if _, err := New(good, badPolicy); err == nil {
		t.Error("a bad policy is accepted")
	}
	noRegion := ok
	noRegion.Regions = nil
	if _, err := New(good, noRegion); err == nil {
		t.Error("no region is accepted")
	}
	badForce := ok
	badForce.Force = "client-secret"
	if _, err := New(good, badForce); err == nil {
		t.Error("a bad force is accepted")
	}
}

func TestNothingToDoIsQuiet(t *testing.T) {
	st := newStore().with(rotation.Link, kidAt(now.Add(-10*day))).with(rotation.Token, kidAt(now.Add(-10*day)))
	rec := &recorder{}
	if newRotator(t, st, st, rec, Options{}).Run(t.Context()) {
		t.Fatalf("failed:\n%s", rec.text())
	}
	if !strings.Contains(rec.text(), "nothing to do") || len(st.writes()) != 0 {
		t.Errorf("report:\n%s", rec.text())
	}
}
