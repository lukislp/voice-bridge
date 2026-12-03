package claimscheck

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/core"
)

// Source scans over the production code of the bridge. They read tokens, not text, so a
// sentence in a comment does not count and a call in code cannot hide in one.

var (
	// os members that write, create or remove something, or that name an output stream.
	osOutput = []string{"Stdout", "Stderr", "WriteFile", "Create", "CreateTemp", "OpenFile", "Mkdir", "MkdirAll",
		"MkdirTemp", "Remove", "RemoveAll", "Rename", "Truncate", "Chmod", "Symlink", "Link"}
	// fmt members that print to standard output.
	fmtOutput = []string{"Print", "Printf", "Println"}
	// request members and header names that identify the client.
	clientMembers = []string{"RemoteAddr", "UserAgent", "Referer"}
	clientHeaders = regexp.MustCompile(`(?i)x-forwarded|x-real-ip|cf-connecting|true-client-ip|forwarded-for|"referer"`)
)

// scanSource returns what one Go source file does that the claims forbid, as short findings.
func scanSource(src []byte) []string {
	fset := token.NewFileSet()
	file := fset.AddFile("scan.go", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0) // mode 0: comments are skipped

	type item struct {
		tok token.Token
		lit string
	}
	var items []item
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		items = append(items, item{tok, lit})
	}

	var found []string
	for i, it := range items {
		switch it.tok {
		case token.STRING:
			switch it.lit {
			case `"log"`, `"log/slog"`:
				found = append(found, "import "+it.lit)
			}
			if clientHeaders.MatchString(it.lit) {
				found = append(found, "client identifying header "+it.lit)
			}
			// A header read, not the header the bridge sets on its own outgoing calls.
			if strings.EqualFold(it.lit, `"user-agent"`) && i >= 2 && items[i-1].tok == token.LPAREN &&
				items[i-2].tok == token.IDENT && (items[i-2].lit == "Get" || items[i-2].lit == "Values") {
				found = append(found, "read of the User-Agent header")
			}
		case token.IDENT:
			if i+2 < len(items) && items[i+1].tok == token.PERIOD && items[i+2].tok == token.IDENT {
				member := items[i+2].lit
				switch {
				case it.lit == "os" && slices.Contains(osOutput, member):
					found = append(found, "os."+member)
				case it.lit == "fmt" && slices.Contains(fmtOutput, member):
					found = append(found, "fmt."+member)
				case it.lit == "ioutil":
					found = append(found, "ioutil."+member)
				}
			}
			if (it.lit == "println" || it.lit == "print") && i+1 < len(items) && items[i+1].tok == token.LPAREN &&
				(i == 0 || items[i-1].tok != token.PERIOD) {
				found = append(found, "builtin "+it.lit)
			}
			if i > 0 && items[i-1].tok == token.PERIOD && slices.Contains(clientMembers, it.lit) {
				found = append(found, "read of ."+it.lit)
			}
		}
	}
	return found
}

// productionFiles lists the non-test Go files of the bridge, relative to the repository root.
func productionFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, dir := range []string{"cmd", "internal", "skills"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				rel, _ := filepath.Rel(root, path)
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}
	if len(files) < 40 {
		t.Fatalf("only %d production files found: the scan would check almost nothing", len(files))
	}
	return files
}

var mainFile = regexp.MustCompile(`^cmd/[^/]+/main\.go$`)

// allowedInMain is what a binary's main.go may do: write the one startup failure line to standard
// error and build a logger that discards (the HTTP server's own error log).
var allowedInMain = map[string]int{`import "log"`: 1, "os.Stderr": 1}

func TestNoProductionCodeLogsPrintsOrWritesAFile(t *testing.T) {
	scanned := 0
	for _, path := range productionFiles(t) {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))) //nolint:gosec // the path comes from walking the repository
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		budget := map[string]int{}
		if mainFile.MatchString(path) {
			for k, v := range allowedInMain {
				budget[k] = v
			}
		}
		for _, f := range scanSource(src) {
			if strings.Contains(f, "client identifying") || strings.Contains(f, "read of") {
				continue // the other scan
			}
			if budget[f] > 0 {
				budget[f]--
				continue
			}
			t.Errorf("%s: %s: the bridge writes no log, prints nothing and writes no file (docs/privacy-claims.md, B1 and B2)", path, f)
		}
	}
	if scanned == 0 {
		t.Fatal("nothing was scanned")
	}
}

func TestNoProductionCodeReadsClientIdentifyingInput(t *testing.T) {
	for _, path := range productionFiles(t) {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))) //nolint:gosec // the path comes from walking the repository
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range scanSource(src) {
			if strings.Contains(f, "client identifying") || strings.Contains(f, "read of") {
				t.Errorf("%s: %s: the bridge reads no client address, forwarding header, user agent or referer (docs/privacy-claims.md, B7)", path, f)
			}
		}
	}
}

func TestTheScanFindsWhatItMustAndIgnoresComments(t *testing.T) {
	bad := map[string]string{
		"import \"log\"":                "package p\nimport \"log\"\n",
		"import \"log/slog\"":           "package p\nimport (\n\t\"log/slog\"\n)\n",
		"os.Stderr":                     "package p\nfunc f() { _ = os.Stderr }\n",
		"os.WriteFile":                  "package p\nfunc f() { _ = os.WriteFile(\"x\", nil, 0) }\n",
		"os.CreateTemp":                 "package p\nfunc f() { _, _ = os.CreateTemp(\"\", \"\") }\n",
		"fmt.Println":                   "package p\nfunc f() { fmt.Println(1) }\n",
		"builtin println":               "package p\nfunc f() { println(1) }\n",
		"ioutil.WriteFile":              "package p\nfunc f() { _ = ioutil.WriteFile(\"x\", nil, 0) }\n",
		"read of .RemoteAddr":           "package p\nfunc f(r *R) string { return r.RemoteAddr }\n",
		"read of .UserAgent":            "package p\nfunc f(r *R) string { return r.UserAgent() }\n",
		"read of the User-Agent header": "package p\nfunc f(r *R) string { return r.Header.Get(\"User-Agent\") }\n",
		"client identifying header \"X-Forwarded-For\"":  "package p\nfunc f(r *R) string { return r.Header.Get(\"X-Forwarded-For\") }\n",
		"client identifying header \"CF-Connecting-IP\"": "package p\nvar h = \"CF-Connecting-IP\"\n",
	}
	for want, src := range bad {
		if !slices.Contains(scanSource([]byte(src)), want) {
			t.Errorf("the scan missed %q in %q (found %v)", want, src, scanSource([]byte(src)))
		}
	}
	good := []string{
		"package p\n// os.Stderr and fmt.Println and r.RemoteAddr in a comment, \"log\" too\nfunc f() {}\n",
		"package p\n/* os.WriteFile(x) */\nfunc f() {}\n",
		"package p\nfunc f(r *R) { r.Header.Set(\"User-Agent\", \"bridge\") }\n", // an outgoing header
		"package p\nfunc f() { _ = os.ReadFile(\"x\"); _ = os.Getenv(\"y\"); _ = fmt.Sprintf(\"%d\", 1) }\n",
		"package p\nfunc f(b *B) { b.print(1) }\n", // a method named print is not the builtin
	}
	for _, src := range good {
		if got := scanSource([]byte(src)); len(got) != 0 {
			t.Errorf("the scan flagged %q: %v", src, got)
		}
	}
}

// TestSealedTokenHoldsNeitherKeyNorOrigin backs claim B5: the text of a token, and the bytes
// behind it, hold neither the server API key nor the server address. The control is that the same
// token does open, and gives both back.
func TestSealedTokenHoldsNeitherKeyNorOrigin(t *testing.T) {
	key := make([]byte, core.KeyLen)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	ring, err := core.NewKeyRing(core.PurposeToken, map[string][]byte{"t1": key})
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := core.NewSealer(core.Instance{AppID: "app", SkillID: "skill-1"}, nil, ring)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := core.ParseOrigin("https://study.example.org")
	if err != nil {
		t.Fatal(err)
	}
	link := core.Link{APIKey: "sk_live_0123456789abcdef", Origin: origin, UserID: "user-4242", TimeZone: "Europe/Berlin"}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	for _, typ := range []core.TokenType{core.TypeAccess, core.TypeRefresh} {
		tok, err := sealer.SealGrant(typ, link, now, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(tok, ".")
		if len(parts) != 4 {
			t.Fatalf("token %q has %d parts", tok, len(parts))
		}
		blob, err := base64.RawURLEncoding.DecodeString(parts[3])
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{link.APIKey, "study.example.org", link.UserID, "Europe/Berlin"} {
			if strings.Contains(tok, secret) || bytes.Contains(blob, []byte(secret)) {
				t.Errorf("a %s token holds %q in the clear", typ, secret)
			}
		}
		g, err := sealer.OpenGrant(typ, tok, now)
		if err != nil {
			t.Fatalf("control: the %s token does not open: %v", typ, err)
		}
		if g.Link.APIKey != link.APIKey || g.Link.Origin.String() != origin.String() {
			t.Errorf("control: the %s token does not give the link back", typ)
		}
	}
}
