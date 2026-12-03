package rotation

import (
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
)

var (
	// The planner is generic over regions; the bridge runs in one, the tests use two so that
	// a partly written kid can be expressed.
	regions = []string{"eu-central-1", "eu-west-1"}
	// now is a scheduled run: 2027-03-01 03:17 UTC.
	now = time.Date(2027, 3, 1, 3, 17, 0, 0, time.UTC)
)

// both puts every kid in both regions.
func both(t KeyType, kids ...string) KeySet {
	return KeySet{Type: t, Regions: regions, Present: map[string][]string{regions[0]: kids, regions[1]: kids}}
}

// with adds kids to one region of a set.
func (s KeySet) with(region string, kids ...string) KeySet {
	p := map[string][]string{}
	for r, k := range s.Present {
		p[r] = append([]string(nil), k...)
	}
	p[region] = append(p[region], kids...)
	s.Present = p
	return s
}

// kidAt names a kid of the hour of at.
func kidAt(at time.Time, n string) string { return at.UTC().Format("2006010215") + "-" + n }

func actionStrings(as []KeyAction) []string {
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.String())
	}
	return out
}

func TestPlanKeyType(t *testing.T) {
	p := DefaultPolicy()
	young := kidAt(now.Add(-10*day), "1")                  // active 10 days
	due := kidAt(now.Add(-88*day), "1")                    // 88 days: due with the 72-hour lead
	notDue := kidAt(now.Add(-86*day-time.Hour), "1")       // 86 days and an hour: not due yet
	stageAt := time.Date(2027, 3, 4, 4, 0, 0, 0, time.UTC) // ceil(now + 72 h)
	newKid := kidAt(stageAt, "1")
	staged := kidAt(now.Add(48*time.Hour), "1")
	stageText := func(typ string) string {
		return "stage " + typ + " kid " + newKid + ", active from 2027-03-04 04:00 UTC, in eu-central-1, eu-west-1"
	}

	tests := []struct {
		name        string
		set         KeySet
		force       bool
		policy      *Policy
		wantActions []string
		wantCurrent string
		wantAlert   bool
		wantText    string
	}{
		{
			name:        "current kid, not due: nothing",
			set:         both(Token, young),
			wantCurrent: young,
			wantText:    "not due",
		},
		{
			name:        "current kid just short of due: nothing",
			set:         both(Token, notDue),
			wantCurrent: notDue,
		},
		{
			name:        "current kid due: stage the next one 72 hours ahead, at a full hour",
			set:         both(Token, due),
			wantCurrent: due,
			wantActions: []string{stageText("token")},
		},
		{
			name:        "the link key is due on the same cadence",
			set:         both(Link, due),
			wantCurrent: due,
			wantActions: []string{stageText("link")},
		},
		{
			name:        "the legacy day form is due on its day",
			set:         both(Link, "20261130-1"),
			wantCurrent: "20261130-1",
			wantActions: []string{stageText("link")},
		},
		{
			name:        "force stages a young type",
			set:         both(Link, young),
			force:       true,
			wantCurrent: young,
			wantActions: []string{stageText("link")},
		},
		{
			name:        "force with a kid already staged stages nothing more",
			set:         both(Token, young, staged),
			force:       true,
			wantCurrent: young,
			wantText:    "already staged",
		},
		{
			name:        "due with a kid already staged stages nothing more",
			set:         both(Token, due, staged),
			wantCurrent: due,
			wantText:    "already staged",
		},
		{
			name:  "a manual run with the 2-hour minimum lead stages at the next full hour after now plus 2 hours",
			set:   both(Link, young),
			force: true,
			policy: func() *Policy {
				q := DefaultPolicy()
				q.Lead = MinLead
				return &q
			}(),
			wantCurrent: young,
			wantActions: []string{"stage link kid 2027030106-1, active from 2027-03-01 06:00 UTC, in eu-central-1, eu-west-1"},
		},
		{
			name:        "a partly written kid far from its activation is deleted and a fresh one staged under the next serial",
			set:         both(Token, due).with(regions[0], newKid),
			wantCurrent: due,
			wantActions: []string{
				"delete token kid " + newKid + " (partly written) in eu-central-1",
				"stage token kid " + kidAt(stageAt, "2") + ", active from 2027-03-04 04:00 UTC, in eu-central-1, eu-west-1",
			},
		},
		{
			name:        "a partly written kid is deleted even when no stage is due",
			set:         both(Token, young).with(regions[1], staged),
			wantCurrent: young,
			wantActions: []string{"delete token kid " + staged + " (partly written) in eu-west-1"},
		},
		{
			name:      "a partly written kid less than an hour from activation: change nothing, alert",
			set:       both(Token, due).with(regions[0], kidAt(now.Add(30*time.Minute), "1")),
			wantAlert: true,
			wantText:  "exists only in eu-central-1",
		},
		{
			name:      "a partly written kid that is already active: change nothing, alert",
			set:       both(Token, young).with(regions[1], kidAt(now.Add(-time.Hour), "1")),
			wantAlert: true,
		},
		{
			name:        "a retire whose delete failed in one region is finished, not alerted",
			set:         both(Link, kidAt(now.Add(-2*day), "1")).with(regions[1], kidAt(now.Add(-30*day), "1")),
			wantCurrent: kidAt(now.Add(-2*day), "1"),
			wantActions: []string{"delete link kid " + kidAt(now.Add(-30*day), "1") + " (retired) in eu-west-1"},
		},
		{
			name:      "an old token kid in one region whose successor is not yet past the retire time: alert",
			set:       both(Token, kidAt(now.Add(-10*day), "1")).with(regions[0], kidAt(now.Add(-200*day), "1")),
			wantAlert: true,
			wantText:  "exists only in eu-central-1",
		},
		{
			name:      "an active kid in one region above the current one is no retire: alert",
			set:       both(Link, kidAt(now.Add(-30*day), "1")).with(regions[0], kidAt(now.Add(-2*day), "1")),
			wantAlert: true,
		},
		{
			name:        "a token kid is retired 372 days after its successor activated",
			set:         both(Token, kidAt(now.Add(-500*day), "1"), kidAt(now.Add(-372*day), "1")),
			wantCurrent: kidAt(now.Add(-372*day), "1"),
			wantActions: []string{
				stageText("token"),
				"delete token kid " + kidAt(now.Add(-500*day), "1") + " (retired) in eu-central-1, eu-west-1",
			},
		},
		{
			name:        "a token kid stays until the 372 days are over",
			set:         both(Token, kidAt(now.Add(-500*day), "1"), kidAt(now.Add(-371*day), "1")),
			wantCurrent: kidAt(now.Add(-371*day), "1"),
			wantActions: []string{stageText("token")},
			wantText:    "retires at",
		},
		{
			name:        "a link kid is retired one day after its successor activated",
			set:         both(Link, kidAt(now.Add(-30*day), "1"), kidAt(now.Add(-day), "1")),
			wantCurrent: kidAt(now.Add(-day), "1"),
			wantActions: []string{"delete link kid " + kidAt(now.Add(-30*day), "1") + " (retired) in eu-central-1, eu-west-1"},
		},
		{
			name:        "a link kid stays for the day after its successor activated",
			set:         both(Link, kidAt(now.Add(-30*day), "1"), kidAt(now.Add(-23*time.Hour), "1")),
			wantCurrent: kidAt(now.Add(-23*time.Hour), "1"),
			wantText:    "retires at",
		},
		{
			name:        "three old kids: each retires by its own successor",
			set:         both(Link, kidAt(now.Add(-9*day), "1"), kidAt(now.Add(-8*day), "1"), kidAt(now.Add(-12*time.Hour), "1")),
			wantCurrent: kidAt(now.Add(-12*time.Hour), "1"),
			wantActions: []string{"delete link kid " + kidAt(now.Add(-9*day), "1") + " (retired) in eu-central-1, eu-west-1"},
		},
		{
			name:        "a kid that activates exactly now is current",
			set:         both(Link, kidAt(now.Add(-5*day), "1"), now.Truncate(time.Hour).Format("2006010215")+"-1"),
			wantCurrent: now.Truncate(time.Hour).Format("2006010215") + "-1",
		},
		{
			name:      "a kid shaped like a date that is no date: alert, change nothing",
			set:       both(Token, due, "2027023099-1"),
			wantAlert: true,
			wantText:  "not a UTC day or hour",
		},
		{
			name:      "no kid in every region: alert",
			set:       KeySet{Type: Token, Regions: regions, Present: map[string][]string{}},
			wantAlert: true,
			wantText:  "by hand",
		},
		{
			name:        "only a future kid: alert",
			set:         both(Token, staged),
			wantCurrent: staged,
			wantAlert:   true,
			wantText:    "no kid is active",
		},
		{
			name:        "a staged kid that sorts below the current one: alert",
			set:         both(Token, "k9", "2099010100-1"),
			wantCurrent: "k9",
			wantAlert:   true,
			wantText:    "would never sign",
		},
		{
			name:        "a kid without a date that sorts above any new kid: alert instead of a stage that never signs",
			set:         both(Token, "k1"),
			wantCurrent: "k1",
			wantAlert:   true,
			wantText:    "would not sort above",
		},
		{
			name:      "no regions: alert",
			set:       KeySet{Type: Token},
			wantAlert: true,
		},
		{
			name:        "a kid listed twice in one region counts once",
			set:         KeySet{Type: Token, Regions: regions, Present: map[string][]string{regions[0]: {young, young}, regions[1]: {young}}},
			wantCurrent: young,
		},
		{
			name:        "one region only, as the bridge runs: due",
			set:         KeySet{Type: Token, Regions: regions[:1], Present: map[string][]string{regions[0]: {due}}},
			wantCurrent: due,
			wantActions: []string{"stage token kid " + newKid + ", active from 2027-03-04 04:00 UTC, in eu-central-1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pol := p
			if tt.policy != nil {
				pol = *tt.policy
			}
			got := PlanKeyType(tt.set, now, pol, tt.force)
			if g := actionStrings(got.Actions); !reflect.DeepEqual(g, tt.wantActions) && (len(g) != 0 || len(tt.wantActions) != 0) {
				t.Errorf("actions:\n got %q\nwant %q", g, tt.wantActions)
			}
			if got.Current != tt.wantCurrent {
				t.Errorf("current = %q, want %q", got.Current, tt.wantCurrent)
			}
			if got.Blocked() != tt.wantAlert {
				t.Errorf("alert = %v, want %v (%v)", got.Blocked(), tt.wantAlert, got.Findings)
			}
			if tt.wantAlert && len(got.Actions) != 0 {
				t.Errorf("an alerting plan has actions: %v", got.Actions)
			}
			if tt.wantText != "" && !findingsContain(got.Findings, tt.wantText) {
				t.Errorf("no finding contains %q: %v", tt.wantText, got.Findings)
			}
			// Idempotence: the same observation and time give the same plan.
			if again := PlanKeyType(tt.set, now, pol, tt.force); !reflect.DeepEqual(again, got) {
				t.Errorf("a second plan differs:\n%v\n%v", again, got)
			}
		})
	}
}

func findingsContain(fs []Finding, s string) bool {
	for _, f := range fs {
		if strings.Contains(f.Text, s) {
			return true
		}
	}
	return false
}

// apply carries out a plan on a set, as a successful run would.
func apply(set KeySet, actions []KeyAction) KeySet {
	present := map[string][]string{}
	for r, k := range set.Present {
		present[r] = append([]string(nil), k...)
	}
	for _, a := range actions {
		for _, r := range a.Regions {
			switch a.Kind {
			case StageKid:
				present[r] = append(present[r], a.Kid)
			case DeleteKid:
				var keep []string
				for _, k := range present[r] {
					if k != a.Kid {
						keep = append(keep, k)
					}
				}
				present[r] = keep
			}
		}
	}
	set.Present = present
	return set
}

// TestPlanAfterApplyIsQuiet: once a run carried out its plan, the next run at the same time
// plans nothing more (the state is re-entrant and converges).
func TestPlanAfterApplyIsQuiet(t *testing.T) {
	p := DefaultPolicy()
	for _, set := range []KeySet{
		both(Token, kidAt(now.Add(-500*day), "1"), kidAt(now.Add(-373*day), "1")),
		both(Token, kidAt(now.Add(-88*day), "1")).with(regions[0], "2027030404-1"),
		both(Link, kidAt(now.Add(-30*day), "1"), kidAt(now.Add(-2*day), "1")),
	} {
		first := PlanKeyType(set, now, p, true)
		if first.Blocked() || len(first.Actions) == 0 {
			t.Fatalf("setup: %v", first)
		}
		second := PlanKeyType(apply(set, first.Actions), now, p, true)
		if len(second.Actions) != 0 || second.Blocked() {
			t.Errorf("after applying %v the next plan still acts: %v %v", actionStrings(first.Actions), actionStrings(second.Actions), second.Findings)
		}
	}
}

// TestFullCycle walks the token rotation day by day for three years: a kid is staged about
// every 90 days, activates 72 hours later, and is retired 372 days after its successor
// activated. At no point is the current kid deleted, a retired kid is never younger than its
// window, and every day's plan is re-entrant.
func TestFullCycle(t *testing.T) {
	p := DefaultPolicy()
	start := time.Date(2027, 1, 1, 3, 17, 0, 0, time.UTC)
	set := both(Token, "2027010100-1")
	var stagedOn []time.Time
	maxRing := 0
	for d := 0; d < 1100; d++ {
		at := start.Add(time.Duration(d) * day)
		plan := PlanKeyType(set, at, p, false)
		if plan.Blocked() {
			t.Fatalf("day %d: %v", d, plan.Findings)
		}
		for _, a := range plan.Actions {
			switch a.Kind {
			case DeleteKid:
				if a.Kid == plan.Current {
					t.Fatalf("day %d: deletes the current kid", d)
				}
				// The retired kid's successor has been active for the retire window.
				retiredFrom, _ := core.ParseKID(a.Kid)
				var succ time.Time
				for _, k := range set.Present[regions[0]] {
					if at2, _ := core.ParseKID(k); k > a.Kid && !at2.After(at) && (succ.IsZero() || at2.Before(succ)) {
						succ = at2
					}
				}
				if succ.IsZero() || at.Sub(succ) < p.Retire[Token] || retiredFrom.After(succ) {
					t.Fatalf("day %d: retires %s too early (successor active from %s)", d, a.Kid, succ)
				}
			case StageKid:
				stagedOn = append(stagedOn, at)
			}
		}
		set = apply(set, plan.Actions)
		maxRing = max(maxRing, len(set.Present[regions[0]]))
	}
	if len(stagedOn) < 11 || len(stagedOn) > 13 {
		t.Errorf("staged %d times in three years: %v", len(stagedOn), stagedOn)
	}
	for i := 1; i < len(stagedOn); i++ {
		if gap := stagedOn[i].Sub(stagedOn[i-1]); gap < 85*day || gap > 95*day {
			t.Errorf("staged %s after the previous one", gap)
		}
	}
	// staged + current + the kids inside the 372-day window: 90-day cadence keeps five or six.
	if maxRing > 7 {
		t.Errorf("the ring grew to %d kids", maxRing)
	}
}

// TestInvariantsHoldOnRandomStates checks the invariants of PlanKeyType on many generated
// states: it never deletes the current kid, a staged kid or the last active one, never stages
// an existing kid, and a staged kid sorts above every kid that stays.
func TestInvariantsHoldOnRandomStates(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a seeded generator of test states, reproducible on purpose
	p := DefaultPolicy()
	for i := 0; i < 5000; i++ {
		set := KeySet{Type: KeyTypes[rng.IntN(len(KeyTypes))], Regions: regions, Present: map[string][]string{}}
		n := rng.IntN(5)
		for j := 0; j < n; j++ {
			kid := kidAt(now.Add(time.Duration(rng.IntN(400*24)-300*24)*time.Hour), "1")
			switch rng.IntN(5) {
			case 0:
				set.Present[regions[0]] = append(set.Present[regions[0]], kid)
			case 1:
				set.Present[regions[1]] = append(set.Present[regions[1]], kid)
			default:
				set.Present[regions[0]] = append(set.Present[regions[0]], kid)
				set.Present[regions[1]] = append(set.Present[regions[1]], kid)
			}
		}
		plan := PlanKeyType(set, now, p, rng.IntN(2) == 0)
		complete := map[string]time.Time{}
		all := map[string]bool{}
		for _, k := range set.Present[regions[0]] {
			all[k] = true
			for _, k2 := range set.Present[regions[1]] {
				if k == k2 {
					at, _ := core.ParseKID(k)
					complete[k] = at
				}
			}
		}
		for _, k := range set.Present[regions[1]] {
			all[k] = true
		}
		current, _ := core.SelectKID(complete, now)
		deleted := map[string]bool{}
		for _, a := range plan.Actions {
			switch a.Kind {
			case DeleteKid:
				deleted[a.Kid] = true
				if a.Kid == current && a.Reason == Retired {
					t.Fatalf("deletes the current kid %s: %v", current, set)
				}
				if at, ok := complete[a.Kid]; ok && at.After(now) {
					t.Fatalf("deletes the staged kid %s", a.Kid)
				}
			case StageKid:
				if all[a.Kid] {
					t.Fatalf("stages the existing kid %s", a.Kid)
				}
				// Partly written kids deleted by the same plan need not sort below the new
				// one; every kid that stays must.
				for k := range all {
					if a.Kid <= k && !deleted[k] {
						t.Fatalf("stages %s, which does not sort above %s", a.Kid, k)
					}
				}
				if a.ActiveFrom.Sub(now) < p.Lead {
					t.Fatalf("stages %s less than the lead ahead", a.Kid)
				}
			}
		}
		active := 0
		for k, at := range complete {
			if !at.After(now) && !deleted[k] {
				active++
			}
		}
		if len(complete) > 0 && !plan.Blocked() && active == 0 {
			t.Fatalf("no active kid would remain: %v -> %v", set, actionStrings(plan.Actions))
		}
	}
}

func TestPlanKeysForcesOneTypeOnly(t *testing.T) {
	p := DefaultPolicy()
	cur := kidAt(now.Add(-5*day), "1")
	plan := PlanKeys([]KeySet{both(Token, cur), both(Link, cur)}, now, p, ForceLink)
	acts := plan.Actions()
	if len(acts) != 1 || acts[0].Type != Link || acts[0].Kind != StageKid {
		t.Fatalf("force link: %v", actionStrings(acts))
	}
	if HasAlert(plan.Findings()) {
		t.Fatalf("unexpected alert: %v", plan.Findings())
	}
	if kid, ok := plan.Current(Token); !ok || kid != cur {
		t.Errorf("current token kid = %q, %v", kid, ok)
	}
	if _, ok := plan.Current("client-secret"); ok {
		t.Error("the client secret is planned")
	}
}

func TestCeilHour(t *testing.T) {
	for in, want := range map[string]string{
		"2027-03-01T03:00:00Z": "2027-03-01T03:00:00Z",
		"2027-03-01T03:00:01Z": "2027-03-01T04:00:00Z",
		"2027-03-01T23:59:59Z": "2027-03-02T00:00:00Z",
	} {
		at, _ := time.Parse(time.RFC3339, in)
		if got := ceilHour(at).Format(time.RFC3339); got != want {
			t.Errorf("ceilHour(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestNewKidSerial(t *testing.T) {
	p := DefaultPolicy()
	cur := kidAt(now.Add(-89*day), "1")
	// Two partial kids of the target hour, far from activation: both deleted, the new kid
	// takes the serial above both.
	set := both(Token, cur).with(regions[0], "2027030404-1").with(regions[1], "2027030404-3")
	plan := PlanKeyType(set, now, p, false)
	var stage KeyAction
	for _, a := range plan.Actions {
		if a.Kind == StageKid {
			stage = a
		}
	}
	if stage.Kid != "2027030404-4" {
		t.Errorf("new kid %q, want 2027030404-4 (%v)", stage.Kid, actionStrings(plan.Actions))
	}
	kids := []string{stage.Kid, cur}
	sort.Strings(kids)
	if kids[1] != stage.Kid {
		t.Errorf("the new kid does not sort last")
	}
	// A kid at the 16 character limit is refused, not truncated.
	long := both(Token, cur)
	long.Present[regions[0]] = append(long.Present[regions[0]], "2027030404-99999")
	long.Present[regions[1]] = append(long.Present[regions[1]], "2027030404-99999")
	if got := PlanKeyType(long, now, p, true); !got.Blocked() && len(got.Actions) != 0 && got.Actions[len(got.Actions)-1].Kind == StageKid && len(got.Actions[len(got.Actions)-1].Kid) > maxKidLen {
		t.Errorf("a kid longer than %d characters was planned", maxKidLen)
	}
}

func TestPolicyAndInputs(t *testing.T) {
	if err := DefaultPolicy().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := DefaultPolicy()
	bad.Lead = 119 * time.Minute
	if bad.Validate() == nil {
		t.Error("a lead under the two-hour minimum is accepted")
	}
	bad = DefaultPolicy()
	bad.Lead, bad.RepairWindow = 3*time.Hour, 3*time.Hour
	if bad.Validate() == nil {
		t.Error("a lead no longer than the repair window is accepted")
	}
	bad = DefaultPolicy()
	bad.Retire = map[KeyType]time.Duration{Token: day}
	if bad.Validate() == nil {
		t.Error("a missing retire time is accepted")
	}
	bad = DefaultPolicy()
	bad.Cadence = bad.Lead
	if bad.Validate() == nil {
		t.Error("a cadence no longer than the lead is accepted")
	}
	for _, s := range []string{"", "none", "link", "token"} {
		if _, err := ParseForce(s); err != nil {
			t.Errorf("ParseForce(%q): %v", s, err)
		}
	}
	for _, s := range []string{"client-secret", "edge", "ticket"} {
		if _, err := ParseForce(s); err == nil {
			t.Errorf("ParseForce(%q) is accepted", s)
		}
	}
	if ValidateRegions(nil) == nil || ValidateRegions([]string{"a", "a"}) == nil || ValidateRegions([]string{"a", "b"}) != nil {
		t.Error("ValidateRegions")
	}
	// The rules of ADR 0001, section 4 and section 11.
	if p := DefaultPolicy(); p.Retire[Token] != 372*day || p.Retire[Link] != day || p.Cadence != 90*day || p.Lead != 72*time.Hour {
		t.Error("the default policy is not the ADR's")
	}
}
