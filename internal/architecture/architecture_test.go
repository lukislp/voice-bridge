// Package architecture holds tests that guard the layering of ADR 0001, section 2. It contains
// no production code. The depguard rules in .golangci.yml check the import rules in CI lint;
// these tests repeat them so that `go test ./...` fails on a violation too, and add the checks
// a linter cannot do: no app name anywhere under internal/, and no skill id, server path or
// cloud provider name in the generic layers.
package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/lukislp/voice-bridge"

// root is the repository root, seen from this package.
const root = "../.."

// goFiles lists the .go files below dir (relative to the repository root), tests included.
func goFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", dir, err)
	}
	if len(files) == 0 {
		t.Fatalf("no Go files below %s: the guard would check nothing", dir)
	}
	return files
}

// importsOf returns the import paths of one Go file.
func importsOf(t *testing.T, file string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parsing %s: %v", file, err)
	}
	var paths []string
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatalf("%s: bad import %s", file, spec.Path.Value)
		}
		paths = append(paths, p)
	}
	return paths
}

// isStdlib reports whether an import path belongs to the standard library: its first element
// has no dot.
func isStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// rule is the import rule of one layer: the standard library plus the listed module
// packages (a trailing "/..." allows the subpackages too).
type rule struct {
	dir   string
	allow []string
}

func (r rule) allows(imp string) bool {
	if isStdlib(imp) {
		return true
	}
	for _, a := range r.allow {
		if base, ok := strings.CutSuffix(a, "/..."); ok {
			if imp == base || strings.HasPrefix(imp, base+"/") {
				return true
			}
		} else if imp == a {
			return true
		}
	}
	return false
}

// rules are the import rules of ADR 0001, section 2 (rules 1 to 4).
var rules = []rule{
	{"internal/core", []string{modulePath + "/internal/core/..."}},
	{"internal/ports", []string{modulePath + "/internal/core/..."}},
	{"internal/linking", []string{modulePath + "/internal/core/...", modulePath + "/internal/ports"}},
	{"internal/voice", []string{modulePath + "/internal/core/...", modulePath + "/internal/ports"}},
	{"skills", []string{modulePath + "/internal/ports", modulePath + "/skills/..."}},
	// The rotation tool (ADR 0001, section 11): a pure planner, its ports and its application layer.
	{"internal/rotation", []string{modulePath + "/internal/core/..."}},
	{"internal/rotationports", []string{modulePath + "/internal/rotation"}},
	{"internal/rotator", []string{modulePath + "/internal/core/...", modulePath + "/internal/rotation", modulePath + "/internal/rotationports"}},
}

func TestLayersImportOnlyWhatTheyMay(t *testing.T) {
	for _, r := range rules {
		for _, file := range goFiles(t, r.dir) {
			for _, imp := range importsOf(t, file) {
				if !r.allows(imp) {
					t.Errorf("%s imports %q: %s may import only the standard library and %v", file, imp, r.dir, r.allow)
				}
			}
		}
	}
}

// TestSkillsStayInTheirOwnFolder: a skill imports no other skill (rule 4).
func TestSkillsStayInTheirOwnFolder(t *testing.T) {
	for _, file := range goFiles(t, "skills") {
		rel, _ := filepath.Rel(filepath.Join(root, "skills"), file)
		app, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		for _, imp := range importsOf(t, file) {
			if rest, ok := strings.CutPrefix(imp, modulePath+"/skills/"); ok && !strings.HasPrefix(rest+"/", app+"/") {
				t.Errorf("%s imports another skill: %q", file, imp)
			}
		}
	}
}

// ioRule forbids standard packages that do I/O in a layer that must not do any. An entry
// ending in "/..." also forbids the subpackages ("net/http/..." covers "net/http/httptest");
// "net" alone is exact, so the pure "net/url" and "net/netip" stay allowed. testsMay lists
// what the layer's tests may still import (reading their own test data).

type ioRule struct {
	dir      string
	forbid   []string
	testsMay []string
	why      string
}

// noIO are the standard packages that open connections or files, run processes, log, or
// bypass the type system.
var noIO = []string{"net", "net/http/...", "net/rpc/...", "net/smtp", "os/...", "log/...", "io/fs",
	"syscall/...", "unsafe", "plugin", "crypto/tls"}

// ioRules: the core does no I/O (rule 1); the application layers reach the world only through
// ports (rule 3); a skill reaches its server only through ports.ServerClient (rule 4).
var ioRules = []ioRule{
	{"internal/core", noIO,
		[]string{"os"}, "the core does no I/O"},
	{"internal/ports", noIO,
		nil, "the ports declare interfaces only"},
	{"internal/linking", noIO,
		nil, "the application layer reaches the world only through ports"},
	{"internal/voice", noIO,
		nil, "the application layer reaches the world only through ports"},
	{"skills", noIO,
		[]string{"os", "io/fs"}, "a skill reaches its server only through ports.ServerClient"},
	{"internal/rotation", noIO,
		nil, "the planner is pure"},
	{"internal/rotationports", noIO,
		nil, "the rotation ports declare interfaces only"},
	{"internal/rotator", noIO,
		nil, "the rotator reaches the world only through the rotation ports"},
}

// hasPathPrefix reports whether imp is p or below p.
func hasPathPrefix(imp, p string) bool { return imp == p || strings.HasPrefix(imp, p+"/") }

// forbids reports whether the rule refuses imp in a file (test or not).
func (r ioRule) forbids(imp string, test bool) bool {
	if test {
		for _, p := range r.testsMay {
			if imp == p {
				return false
			}
		}
	}
	for _, p := range r.forbid {
		if base, ok := strings.CutSuffix(p, "/..."); ok && hasPathPrefix(imp, base) || imp == p {
			return true
		}
	}
	return false
}

func TestInnerLayersDoNoIO(t *testing.T) {
	for _, r := range ioRules {
		for _, file := range goFiles(t, r.dir) {
			test := strings.HasSuffix(file, "_test.go")
			for _, imp := range importsOf(t, file) {
				if r.forbids(imp, test) {
					t.Errorf("%s imports %q: %s", file, imp, r.why)
				}
			}
		}
	}
}

// clientCalls are source patterns of an HTTP client call, refused in the inner layers even
// if an import slipped past the rules above.
var clientCalls = regexp.MustCompile(`http\.Client|http\.Get\(|http\.Post\(|http\.DefaultClient|\.Do\(|httptest\.`)

func TestInnerLayersMakeNoHTTPCalls(t *testing.T) {
	for _, dir := range []string{"internal/core", "internal/ports", "internal/linking", "internal/voice", "skills", "internal/rotation", "internal/rotationports", "internal/rotator"} {
		for _, file := range goFiles(t, dir) {
			src, err := os.ReadFile(file) //nolint:gosec // the path comes from walking the repository
			if err != nil {
				t.Fatal(err)
			}
			if hits := clientCalls.FindAllString(string(src), -1); len(hits) > 0 {
				t.Errorf("%s makes HTTP calls (%v): only adapters may", file, hits)
			}
		}
	}
}

func TestIORulesRefuseViolations(t *testing.T) {
	byDir := map[string]ioRule{}
	for _, r := range ioRules {
		byDir[r.dir] = r
	}
	refused := map[string][]string{
		"internal/core":     {"net", "net/http", "os", "os/exec", "log", "log/slog", "io/fs", "syscall", "unsafe", "crypto/tls"},
		"internal/linking":  {"net/http", "net/http/httptest", "net", "os", "log", "log/slog"},
		"internal/voice":    {"net/http", "net/http/httptest", "os", "log/slog"},
		"skills":            {"net/http", "net", "log", "crypto/tls"},
		"internal/rotator":  {"net/http", "net", "os", "os/exec", "log/slog", "crypto/tls"},
		"internal/rotation": {"net/http", "os", "log"},
	}
	for dir, imps := range refused {
		for _, imp := range imps {
			if !byDir[dir].forbids(imp, false) {
				t.Errorf("%s may import %q", dir, imp)
			}
		}
	}
	for dir, imps := range map[string][]string{
		"internal/core":    {"crypto/hkdf", "encoding/json", "net/url", "net/netip", "io", "time"},
		"internal/linking": {"net/url", "context", "sync"},
	} {
		for _, imp := range imps {
			if byDir[dir].forbids(imp, false) {
				t.Errorf("%s may not import %q, which it needs", dir, imp)
			}
		}
	}
	if !byDir["internal/linking"].forbids("os", true) || byDir["internal/core"].forbids("os", true) {
		t.Error("test exceptions")
	}
	for src, want := range map[string]int{
		`c := &http.Client{}`:         1,
		`http.Get(u)`:                 1,
		`resp, err := c.Do(req)`:      1,
		`srv := httptest.NewServer()`: 1,
		`// a sentence about doing`:   0,
	} {
		if got := len(clientCalls.FindAllString(src, -1)); got != want {
			t.Errorf("clientCalls(%q) = %d, want %d", src, got, want)
		}
	}
}

// TestNothingInInternalImportsASkill: the core and every adapter know no app (rule 4); only
// cmd/<app> names a skill (rule 6).
func TestNothingInInternalImportsASkill(t *testing.T) {
	for _, file := range goFiles(t, "internal") {
		for _, imp := range importsOf(t, file) {
			if imp == modulePath+"/skills" || strings.HasPrefix(imp, modulePath+"/skills/") {
				t.Errorf("%s imports %q: nothing under internal/ may import a skill", file, imp)
			}
			if strings.HasPrefix(imp, modulePath+"/cmd/") {
				t.Errorf("%s imports %q", file, imp)
			}
		}
	}
}

// TestOnlyCmdWiresAdapters: no layer but cmd/ imports an adapter; the application layers are
// covered by the rules above, the skills too. This repeats it for every non-adapter package.
func TestOnlyCmdWiresAdapters(t *testing.T) {
	for _, dir := range []string{"internal/core", "internal/ports", "internal/linking", "internal/voice", "skills", "internal/rotation", "internal/rotationports", "internal/rotator"} {
		for _, file := range goFiles(t, dir) {
			for _, imp := range importsOf(t, file) {
				if strings.HasPrefix(imp, modulePath+"/internal/adapters/") {
					t.Errorf("%s imports the adapter %q", file, imp)
				}
			}
		}
	}
}

// appNames are app ids and names; none may appear under internal/, tests included (rule 5).
var appNames = regexp.MustCompile(`(?i)(studyatrium|study\s?atrium|studylife|study\s?life|mowdeck)`)

// genericForbidden are things the generic layers never name in production code: a skill id,
// a server path and a cloud or runtime provider (rule 5). Adapters may name their provider.
var genericForbidden = regexp.MustCompile(`(?i)(amzn1\.ask\.skill|"/api/|\baws\b|\blambda\b|cloudflare|\bssm\b)`)

func TestNoAppNameUnderInternal(t *testing.T) {
	for _, file := range goFiles(t, "internal") {
		if strings.HasSuffix(file, "architecture_test.go") {
			continue // this file names them to forbid them
		}
		src, err := os.ReadFile(file) //nolint:gosec // the path comes from walking internal/
		if err != nil {
			t.Fatal(err)
		}
		if hits := appNames.FindAllString(string(src), -1); len(hits) > 0 {
			t.Errorf("%s names an app (%v): that belongs in a profile or a skill", file, hits)
		}
	}
	// testdata (token vectors) too.
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.Contains(filepath.ToSlash(path), "/testdata/") {
			return err
		}
		src, err := os.ReadFile(path) //nolint:gosec // the path comes from walking internal/
		if err != nil {
			return err
		}
		if appNames.Match(src) {
			t.Errorf("%s names an app", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenericLayersNameNoSkillPathOrProvider(t *testing.T) {
	for _, dir := range []string{"internal/core", "internal/ports", "internal/linking", "internal/voice", "internal/rotation", "internal/rotationports", "internal/rotator"} {
		for _, file := range goFiles(t, dir) {
			if strings.HasSuffix(file, "_test.go") {
				continue // test data may hold example ids and paths
			}
			src, err := os.ReadFile(file) //nolint:gosec // the path comes from walking internal/
			if err != nil {
				t.Fatal(err)
			}
			if hits := genericForbidden.FindAllString(string(src), -1); len(hits) > 0 {
				t.Errorf("%s names %v: that belongs in the profile or an adapter", file, hits)
			}
		}
	}
}

// The checks have teeth.

func TestRulesRefuseWhatTheyMust(t *testing.T) {
	refused := map[string][]string{
		"internal/core":    {modulePath + "/internal/ports", modulePath + "/internal/adapters/safehttp", "github.com/aws/aws-sdk-go-v2"},
		"internal/ports":   {modulePath + "/internal/linking", modulePath + "/internal/adapters/keys"},
		"internal/linking": {modulePath + "/internal/voice", modulePath + "/internal/adapters/safehttp", modulePath + "/skills/studyatrium", "golang.org/x/net/http2"},
		"internal/voice":   {modulePath + "/internal/linking", modulePath + "/internal/adapters/alexa", modulePath + "/skills/studyatrium"},
		"skills":           {modulePath + "/internal/core", modulePath + "/internal/adapters/safehttp", modulePath + "/internal/voice", "net/http/x.example.org"},
		// The rotation layers (ADR 0001, section 11).
		"internal/rotation":      {modulePath + "/internal/ports", modulePath + "/internal/rotationports", modulePath + "/internal/adapters/awsrotate"},
		"internal/rotationports": {modulePath + "/internal/core", modulePath + "/internal/rotator", modulePath + "/internal/adapters/awsrotate"},
		"internal/rotator":       {modulePath + "/internal/ports", modulePath + "/internal/adapters/awsrotate", modulePath + "/internal/adapters/ghactions", "github.com/aws/aws-sdk-go-v2"},
	}
	for _, r := range rules {
		for _, imp := range refused[r.dir] {
			if r.allows(imp) && !isStdlib(imp) {
				t.Errorf("%s may import %q", r.dir, imp)
			}
		}
	}
	if !rules[0].allows(modulePath+"/internal/core/alexa") || !rules[4].allows(modulePath+"/skills/studyatrium/texts") {
		t.Error("allowed subpackages refused")
	}
}

func TestScannersFindViolations(t *testing.T) {
	for src, want := range map[string]int{
		`const app = "StudyAtrium"`:      1,
		`// study atrium and Study Life`: 2,
		`"mowdeck"`:                      1,
		`// a neutral sentence`:          0,
	} {
		if got := len(appNames.FindAllString(src, -1)); got != want {
			t.Errorf("appNames(%q) = %d, want %d", src, got, want)
		}
	}
	for src, want := range map[string]int{
		`id := "amzn1.ask.skill.123"`:      1,
		`p := "/api/courses"`:              1,
		`// runs on AWS Lambda`:            2,
		`// behind Cloudflare`:             1,
		`// the laws of a flawless sample`: 0,
	} {
		if got := len(genericForbidden.FindAllString(src, -1)); got != want {
			t.Errorf("genericForbidden(%q) = %d, want %d", src, got, want)
		}
	}
}

func TestIsStdlib(t *testing.T) {
	for path, want := range map[string]bool{
		"context": true, "net/http": true, "crypto/hkdf": true,
		"github.com/aws/aws-sdk-go-v2": false, "golang.org/x/net/http2": false, modulePath + "/internal/ports": false,
	} {
		if got := isStdlib(path); got != want {
			t.Errorf("isStdlib(%q) = %v", path, got)
		}
	}
}
