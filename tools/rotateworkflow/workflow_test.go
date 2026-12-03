// Package rotateworkflow only holds a test: it pins the security properties of
// .github/workflows/rotate-keys.yml (ADR 0001, section 11) that a reviewer could otherwise lose in
// a later edit. The repository and its Actions logs are public.
package rotateworkflow

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const workflowPath = "../../.github/workflows/rotate-keys.yml"

func readWorkflow(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// code returns the workflow without comment lines, so a comment may name what the file forbids.
func code(text string) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestNoForbiddenConstruct(t *testing.T) {
	src := code(readWorkflow(t))
	for _, bad := range []string{
		"upload-artifact",    // a key could reach a public artifact
		"set -x",             // shell trace prints values
		"xtrace",             // the same, spelled out
		"--debug",            // tool debug output
		"ACTIONS_STEP_DEBUG", // runner debug logging
		"GITHUB_ENV",         // nothing is handed to later steps through the environment file
		"pull_request",       // never on a pull request
		"push:",              // never on a push
	} {
		if strings.Contains(src, bad) {
			t.Errorf("rotate-keys.yml must not contain %q", bad)
		}
	}
}

// TestOnlyTheRoleSecret allows exactly one secret: the role ARN, a secret only so that GitHub masks
// the account id inside it from the first log line on. The rotation's credential stays the OIDC login.
func TestOnlyTheRoleSecret(t *testing.T) {
	src := code(readWorkflow(t))
	for _, m := range regexp.MustCompile(`secrets\.[A-Za-z0-9_]*`).FindAllString(src, -1) {
		if m != "secrets.AWS_ROTATION_ROLE_ARN" {
			t.Errorf("rotate-keys.yml may reference no secret but AWS_ROTATION_ROLE_ARN, found %q", m)
		}
	}
}

func TestOnlyPinnedActions(t *testing.T) {
	src := code(readWorkflow(t))
	pinned := regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40}( #.*)?$`)
	uses := regexp.MustCompile(`(?m)^\s*(?:- )?uses:\s*(\S.*)$`)
	found := uses.FindAllStringSubmatch(src, -1)
	if len(found) == 0 {
		t.Fatal("no uses: lines found")
	}
	for _, m := range found {
		if !pinned.MatchString(strings.TrimSpace(m[1])) {
			t.Errorf("action is not pinned to a commit SHA: %s", m[1])
		}
	}
}

func TestGuards(t *testing.T) {
	src := code(readWorkflow(t))
	for _, want := range []string{
		"cancel-in-progress: false",
		"group: rotate-${{ matrix.app }}",
		"environment: rotation-${{ matrix.app }}",
		"github.ref == 'refs/heads/main'",
		"github.repository == 'lukislp/voice-bridge'",
		"id-token: write",
		"egress-policy: block",
		"role-to-assume: ${{ secrets.AWS_ROTATION_ROLE_ARN }}",
		"-dry-run=\"$DRY_RUN\"",
		"ENABLED: ${{ vars.ROTATION_SCHEDULE_ENABLED }}",
		`if [ "$ENABLED" != true ]`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("rotate-keys.yml must contain %q", want)
		}
	}
	// A manual run is a dry run unless the input is switched off.
	if !regexp.MustCompile(`(?s)dry_run:.*?default: true`).MatchString(src) {
		t.Error("the dry_run input must default to true")
	}
	// The schedule is off by default: nothing in the file may set the variable.
	if strings.Contains(src, "ROTATION_SCHEDULE_ENABLED: ") {
		t.Error("the workflow must not set ROTATION_SCHEDULE_ENABLED itself")
	}
}

func TestPermissionsStayNarrow(t *testing.T) {
	src := code(readWorkflow(t))
	_, rotate, ok := strings.Cut(src, "\n  rotate:\n")
	if !ok {
		t.Fatal("rotate job not found")
	}
	// GITHUB_OUTPUT only in the prepare job (the app list), never in the rotate job.
	if strings.Contains(rotate, "GITHUB_OUTPUT") {
		t.Error("the rotate job must not write GITHUB_OUTPUT")
	}
	if got := strings.Count(rotate, "id-token: write"); got != 1 {
		t.Errorf("rotate job grants id-token: write %d times, want 1", got)
	}
	if strings.Count(src, "id-token: write") != 1 {
		t.Error("only the rotate job may request the OIDC token")
	}
	for _, broad := range []string{"contents: write", "actions: write", "packages: write", "write-all", "secrets: inherit"} {
		if strings.Contains(src, broad) {
			t.Errorf("rotate-keys.yml must not grant %q", broad)
		}
	}
}

func TestDefaultRegionIsTheBridgesOnly(t *testing.T) {
	src := code(readWorkflow(t))
	for _, region := range []string{"eu-central-1", "us-east-1"} {
		if strings.Contains(src, region) {
			t.Errorf("rotate-keys.yml names %s: the bridge runs in eu-west-1 only", region)
		}
	}
}
