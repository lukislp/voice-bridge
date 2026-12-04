package linking

import (
	"context"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/ports"
)

// quickBudgetFixture has a link budget of 300 ms and server calls of 100 ms, so a server that
// never answers shows how the budget, not the per-call timeout, ends the request (the fake
// upstream ends a call only when its context ends).
func quickBudgetFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, profileWith(t, func(m map[string]any) {
		tm := m["timeouts"].(map[string]any)
		tm["server_call_ms"] = 100
		tm["link_budget_ms"] = 300
	}))
}

// The authorize submit has one deadline of its own, below the function's timeout: a server that
// never answers ends in the bridge's own error page, not in a cut-off function (audit M4).
func TestSubmitAnswersWithinTheLinkBudget(t *testing.T) {
	t.Parallel()
	f := quickBudgetFixture(t)
	f.up.setBlock(true)

	start := time.Now()
	res := f.svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	elapsed := time.Since(start)

	if elapsed > 2*time.Second {
		t.Fatalf("the submit took %v, the budget is 300 ms", elapsed)
	}
	if res.Kind != ShowAddressPage || res.Status != ports.StatusBadGateway || res.Page.Problem != ProblemUnreachable {
		t.Fatalf("result = %+v", res)
	}
	if res.SetBindCookie != "" {
		t.Error("a failed submit set the browser binding cookie")
	}
}

// The budget also covers the key load: a load that outlasts it ends the request with the
// "unavailable" page.
func TestSubmitBudgetCoversTheKeyLoad(t *testing.T) {
	t.Parallel()
	p := profileWith(t, func(m map[string]any) {
		tm := m["timeouts"].(map[string]any)
		tm["server_call_ms"] = 100
		tm["link_budget_ms"] = 300
	})
	slow := &blockingKeys{}
	svc, err := New(Config{Profile: p, Keys: slow, Upstream: newUpstream(healthyRoutes()), Clock: newClock(), Random: &countingRandom{}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res := svc.Submit(context.Background(), submitForm(testAddress), ownSource)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("the submit took %v, the budget is 300 ms", elapsed)
	}
	if res.Kind != ShowErrorPage || res.Status != ports.StatusServiceUnavailable || res.Page.Problem != ProblemUnavailable {
		t.Fatalf("result = %+v", res)
	}
}

// blockingKeys never returns a key set before its context ends.
type blockingKeys struct{}

func (blockingKeys) KeySet(ctx context.Context) (ports.KeySet, error) {
	<-ctx.Done()
	return ports.KeySet{}, ctx.Err()
}

func TestCallbackAnswersWithinTheLinkBudget(t *testing.T) {
	t.Parallel()
	f := quickBudgetFixture(t)
	state := f.startLinking(t)
	f.up.setBlock(true)

	start := time.Now()
	res := f.svc.Callback(context.Background(), callbackQuery(state), f.cookie)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("the callback took %v, the budget is 300 ms", elapsed)
	}
	if res.Kind != ShowErrorPage || res.Status != ports.StatusBadGateway || res.Page.Problem != ProblemServerFailed {
		t.Fatalf("result = %+v", res)
	}
}

// A form post that does not come from the link page itself is refused before any key load, probe
// or cookie (audit M5).
func TestSubmitRefusesForeignSources(t *testing.T) {
	t.Parallel()
	tests := map[string]Source{
		"foreign origin":        {Origin: "https://evil.example.com"},
		"foreign, same-origin":  {Origin: "https://evil.example.com", FetchSite: "same-origin"},
		"opaque origin":         {Origin: "null", FetchSite: "same-origin"},
		"cross-site, no origin": {FetchSite: "cross-site"},
		"same-site, no origin":  {FetchSite: "same-site"},
		"no headers":            {},
	}
	for name, src := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			res := f.svc.Submit(context.Background(), submitForm(testAddress), src)
			if res.Kind != ShowErrorPage || res.Status != ports.StatusForbidden || res.Page.Problem != ProblemBadRequest {
				t.Fatalf("result = %+v", res)
			}
			if res.SetBindCookie != "" || res.Location != "" {
				t.Errorf("a refused post set a cookie or redirected: %+v", res)
			}
			if n := len(f.up.recorded()); n != 0 {
				t.Errorf("a refused post caused %d calls to the server", n)
			}
		})
	}
}

func TestSubmitAcceptsTheLinkPageItself(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]Source{
		"origin":                {Origin: "https://voice.example.org"},
		"fetch site only":       {FetchSite: "same-origin"},
		"origin and fetch site": {Origin: "https://voice.example.org", FetchSite: "same-origin"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			res := f.svc.Submit(context.Background(), submitForm(testAddress), src)
			if res.Kind != Redirect || res.SetBindCookie == "" {
				t.Fatalf("result = %+v", res)
			}
		})
	}
}
