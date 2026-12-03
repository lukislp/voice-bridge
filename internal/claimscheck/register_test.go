package claimscheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// root is the repository root, seen from this package.
const root = "../.."

const registerPath = "docs/privacy-claims.md"

// requiredClaims are the claims the privacy text depends on. Deleting one of them from the
// register is a test failure, so a claim cannot be dropped to make the check pass.
var requiredClaims = []string{
	"B1", "B2", "B3", "B4", "B5", "B6", "B7", "B11", // the bridge code
	"E1", "E2", "E4", "E8", // the edge Worker
	"I1", "I2", "I3", "I4", // the infrastructure
	"P1", // Cloudflare Security Events
}

// claim is one row of the register.
type claim struct {
	ID      string
	Section string
	Cells   []string
}

// ref is one `path::symbol` reference.
type ref struct {
	Claim  string
	Path   string
	Symbol string
}

var (
	idPattern   = regexp.MustCompile(`^[A-Z][0-9]+$`)
	spanPattern = regexp.MustCompile("`([^`]+)`")
)

// parseRegister returns the claim rows of a register: every table row whose first cell is a claim
// id, with the section (the last "## " heading) it stands in.
func parseRegister(text string) []claim {
	var claims []claim
	section := ""
	for _, line := range strings.Split(text, "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			section = strings.TrimSpace(h)
			continue
		}
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if len(cells) > 0 && idPattern.MatchString(cells[0]) {
			claims = append(claims, claim{ID: cells[0], Section: section, Cells: cells})
		}
	}
	return claims
}

// parseRefs returns every `path::symbol` reference in text. A backticked span counts when it has
// "::" and what stands before it looks like a path (no space).
func parseRefs(owner, text string) []ref {
	var refs []ref
	for _, m := range spanPattern.FindAllStringSubmatch(text, -1) {
		path, symbol, ok := strings.Cut(m[1], "::")
		if !ok || path == "" || strings.ContainsAny(path, " \t") || strings.TrimSpace(symbol) == "" {
			continue
		}
		refs = append(refs, ref{Claim: owner, Path: path, Symbol: strings.TrimSpace(symbol)})
	}
	return refs
}

// checkRef reports why a reference does not hold, or "" when it does. read returns the content of
// a file below the repository root.
func checkRef(r ref, read func(path string) (string, bool)) string {
	content, ok := read(r.Path)
	if !ok {
		return "the file " + r.Path + " does not exist"
	}
	isGoTest := strings.HasSuffix(r.Path, "_test.go") && (strings.HasPrefix(r.Symbol, "Test") || strings.HasPrefix(r.Symbol, "Fuzz"))
	if isGoTest {
		if !strings.Contains(content, "func "+r.Symbol+"(") {
			return r.Path + " declares no function " + r.Symbol
		}
		return ""
	}
	if !strings.Contains(content, r.Symbol) {
		return r.Path + " does not contain " + r.Symbol
	}
	return ""
}

func readFromRepo(path string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))) //nolint:gosec // the path comes from the register, read in a test
	if err != nil {
		return "", false
	}
	return string(b), true
}

func readRegister(t *testing.T) string {
	t.Helper()
	text, ok := readFromRepo(registerPath)
	if !ok {
		t.Fatalf("%s is missing", registerPath)
	}
	return text
}

// claimSections are the sections whose rows are claims backed by code or configuration. Their
// rows need an evidence cell and a test cell with at least one reference each.
func isCodeSection(section string) bool { return strings.HasPrefix(section, "Claims ") }

func TestEveryReferenceOfTheRegisterExists(t *testing.T) {
	text := readRegister(t)
	claims := parseRegister(text)
	checked := 0
	for _, c := range claims {
		for _, cell := range c.Cells[1:] {
			for _, r := range parseRefs(c.ID, cell) {
				checked++
				if why := checkRef(r, readFromRepo); why != "" {
					t.Errorf("claim %s: %s (reference %s::%s)", c.ID, why, r.Path, r.Symbol)
				}
			}
		}
	}
	// The prose and the gaps may name files too.
	for _, r := range parseRefs("text", text) {
		if why := checkRef(r, readFromRepo); why != "" {
			t.Errorf("%s (reference %s::%s)", why, r.Path, r.Symbol)
		}
	}
	if checked < 100 {
		t.Errorf("only %d references were checked: the register or the parser lost something", checked)
	}
}

func TestEveryClaimHasItsCellsAndEvidence(t *testing.T) {
	seen := map[string]bool{}
	claims := parseRegister(readRegister(t))
	for _, c := range claims {
		if seen[c.ID] {
			t.Errorf("claim %s appears twice", c.ID)
		}
		seen[c.ID] = true
		want := 4 // # | statement | scope | source
		if isCodeSection(c.Section) {
			want = 5 // # | claim | scope | evidence | tested by
		}
		if len(c.Cells) != want {
			t.Errorf("claim %s has %d cells, want %d (does a cell contain a pipe?)", c.ID, len(c.Cells), want)
			continue
		}
		for i, cell := range c.Cells {
			if cell == "" {
				t.Errorf("claim %s: cell %d is empty", c.ID, i+1)
			}
		}
		if !isCodeSection(c.Section) {
			continue
		}
		for _, i := range []int{3, 4} {
			if len(parseRefs(c.ID, c.Cells[i])) == 0 && !strings.Contains(c.Cells[i], "review only") {
				t.Errorf("claim %s: cell %d has no `path::symbol` reference", c.ID, i+1)
			}
		}
	}
	for _, id := range requiredClaims {
		if !seen[id] {
			t.Errorf("claim %s is required by the privacy text and is missing from the register", id)
		}
	}
}

func TestTheRegisterIsLinkedFromTheReadmeAndTheADR(t *testing.T) {
	for path, link := range map[string]string{
		"README.md": "docs/privacy-claims.md",
		"docs/adr/0001-voice-bridge-architecture-and-contract.md": "../privacy-claims.md",
	} {
		text, ok := readFromRepo(path)
		if !ok {
			t.Errorf("%s is missing", path)
			continue
		}
		if !strings.Contains(text, "]("+link+")") {
			t.Errorf("%s does not link %s", path, link)
		}
	}
}

func TestTheRegisterHasAGapsSection(t *testing.T) {
	if !strings.Contains(readRegister(t), "\n## Gaps\n") {
		t.Error("the register has no Gaps section: what the documentation says and nothing backs must be listed")
	}
}

// The checker has teeth: it must notice a missing file, a missing symbol and a malformed row.

func TestTheCheckerNoticesWhatItMust(t *testing.T) {
	files := map[string]string{
		"a/x_test.go": "package a\n\nfunc TestReal(t *testing.T) {}\n",
		"a/y.go":      "package a\n\nfunc Real() {}\n",
	}
	read := func(path string) (string, bool) { s, ok := files[path]; return s, ok }
	for r, wantFail := range map[ref]bool{
		{Path: "a/x_test.go", Symbol: "TestReal"}:     false,
		{Path: "a/x_test.go", Symbol: "TestGone"}:     true,
		{Path: "a/x_test.go", Symbol: "Real"}:         false, // a plain symbol is a substring
		{Path: "a/y.go", Symbol: "Real"}:              false,
		{Path: "a/y.go", Symbol: "Gone"}:              true,
		{Path: "a/missing.go", Symbol: "Real"}:        true,
		{Path: "a/y.go", Symbol: "TestReal"}:          true, // not a test file: substring only, and it is absent
		{Path: "a/x_test.go", Symbol: "TestRealOnly"}: true, // a prefix of a name is not the name
	} {
		if got := checkRef(r, read) != ""; got != wantFail {
			t.Errorf("checkRef(%+v) failed=%v, want %v", r, got, wantFail)
		}
	}

	refs := parseRefs("X", "see `a/y.go::Real`, `go test ./...`, `not a path::x` and `b/c.tf::run name with spaces`")
	if len(refs) != 2 || refs[0].Path != "a/y.go" || refs[1].Symbol != "run name with spaces" {
		t.Errorf("parseRefs = %+v", refs)
	}

	table := "## Claims x\n\n| # | a | b |\n| --- | --- | --- |\n| B1 | one | two |\n| not an id | x | y |\n\n## Other\n\n| P1 | q |\n"
	got := parseRegister(table)
	if len(got) != 2 || got[0].ID != "B1" || got[0].Section != "Claims x" || got[1].ID != "P1" || got[1].Section != "Other" {
		t.Errorf("parseRegister = %+v", got)
	}
}
