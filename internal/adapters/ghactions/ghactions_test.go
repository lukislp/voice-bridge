package ghactions

import (
	"bytes"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/internal/rotation"
)

func TestReportWritesAnnotationsInActions(t *testing.T) {
	var buf bytes.Buffer
	o := New(&buf, true)
	o.Report(rotation.Finding{Severity: rotation.Info, Text: "token: current kid 2027030404-1, not due"})
	o.Report(rotation.Finding{Severity: rotation.Warning, Text: "careful"})
	o.Report(rotation.Finding{Severity: rotation.Alert, Text: "line one\nline two 100%"})
	out := buf.String()
	for _, want := range []string{"[info] token: current kid", "::warning::careful", "::error::line one%0Aline two 100%25"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestReportIsPlainOutsideActions(t *testing.T) {
	var buf bytes.Buffer
	o := New(&buf, false)
	o.Report(rotation.Finding{Severity: rotation.Alert, Text: "bad"})
	if strings.Contains(buf.String(), "::") || !strings.Contains(buf.String(), "[alert] bad") {
		t.Errorf("output %q", buf.String())
	}
}

func TestSummaryEscapesTableBreakers(t *testing.T) {
	o := New(&bytes.Buffer{}, false)
	o.Report(rotation.Finding{Severity: rotation.Info, Text: "a | b\nc"})
	got := o.Summary("Key rotation for app")
	if !strings.HasPrefix(got, "### Key rotation for app\n\n") || !strings.Contains(got, `- **info** a \| b c`) {
		t.Errorf("summary %q", got)
	}
}
