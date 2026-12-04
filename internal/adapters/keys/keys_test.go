package keys

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/internal/portstest"
)

// Every key here is TEST ONLY: a repeated byte.
func key32(b byte) []byte { return bytes.Repeat([]byte{b}, core.KeyLen) }

func text32(b byte) string { return base64.StdEncoding.EncodeToString(key32(b)) }

const pem = "test-only-client-secret-not-real\n"

// nonCanonical returns another spelling of the same 32 bytes: the last data character
// carries four unused bits, which must be zero; this sets one of them.
func nonCanonical(s string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	i := strings.IndexByte(alphabet, s[42])
	return s[:42] + string(alphabet[i+1]) + s[43:]
}

// source is what both adapters must satisfy; the tests below run against each.
type source interface {
	Keys(ctx context.Context, keyType string) (map[string][]byte, error)
}

var (
	_ ports.KeySource = (*Env)(nil)
	_ ports.KeySource = (*File)(nil)
)

func envSource(vars ...string) source {
	return NewEnv(func() []string { return append([]string{"PATH=/bin", "VB_KEY_OTHER=x"}, vars...) })
}

func fileSource(t *testing.T, files map[string]string) source {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := NewFile(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// both runs one case against the env and the file adapter, built from the same keys.
func both(t *testing.T, keys map[string]map[string]string, run func(t *testing.T, s source)) {
	t.Helper()
	var vars []string
	files := map[string]string{}
	for typ, kids := range keys {
		for kid, val := range kids {
			vars = append(vars, EnvPrefix+strings.ToUpper(strings.ReplaceAll(typ, "-", "_"))+"__"+kid+"="+val)
			files[typ+"/"+kid] = val
		}
	}
	t.Run("env", func(t *testing.T) { run(t, envSource(vars...)) })
	t.Run("file", func(t *testing.T) { run(t, fileSource(t, files)) })
}

// contractKeys turns the contract's key bytes into the stored text of this package.
func contractKeys(kids map[string][]byte) map[string]string {
	out := map[string]string{}
	for kid, k := range kids {
		out[kid] = base64.StdEncoding.EncodeToString(k)
	}
	return out
}

// TestEnvIsAKeySource and TestFileIsAKeySource run the shared contract of the key port (ADR 0001,
// section 2, rule 7).
func TestEnvIsAKeySource(t *testing.T) {
	portstest.KeySourceContract(t, portstest.KeySourceAdapter{
		New: func(_ *testing.T, keyType string, kids map[string][]byte, _ int) ports.KeySource {
			var vars []string
			for kid, v := range contractKeys(kids) {
				vars = append(vars, EnvPrefix+strings.ToUpper(strings.ReplaceAll(keyType, "-", "_"))+"__"+kid+"="+v)
			}
			return envSource(vars...)
		},
		NewMalformed: func(_ *testing.T, keyType, kid, value string, _ int) ports.KeySource {
			return envSource(EnvPrefix + strings.ToUpper(strings.ReplaceAll(keyType, "-", "_")) + "__" + kid + "=" + value)
		},
	})
}

func TestFileIsAKeySource(t *testing.T) {
	portstest.KeySourceContract(t, portstest.KeySourceAdapter{
		New: func(t *testing.T, keyType string, kids map[string][]byte, _ int) ports.KeySource {
			files := map[string]string{}
			for kid, v := range contractKeys(kids) {
				files[keyType+"/"+kid] = v
			}
			if len(files) == 0 {
				// A directory of the type with no file in it is the "no keys" case of this source.
				files[keyType+"/.keep"] = ""
			}
			return fileSource(t, files)
		},
		NewMalformed: func(t *testing.T, keyType, kid, value string, _ int) ports.KeySource {
			return fileSource(t, map[string]string{keyType + "/" + kid: value})
		},
	})
}

func TestBothSourcesReturnEveryKidOfTheTypeAndNothingElse(t *testing.T) {
	both(t, map[string]map[string]string{
		"token": {"20261201-1": text32(1), "20261201-2": text32(2)},
		"link":  {"k1": text32(3)},
	}, func(t *testing.T, s source) {
		got, err := s.Keys(context.Background(), "token")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || !bytes.Equal(got["20261201-1"], key32(1)) || !bytes.Equal(got["20261201-2"], key32(2)) {
			t.Fatalf("keys of the token type wrong: %d entries", len(got))
		}
		got, err = s.Keys(context.Background(), "link")
		if err != nil || len(got) != 1 || !bytes.Equal(got["k1"], key32(3)) {
			t.Fatalf("keys of the link type wrong: %v", err)
		}
	})
}

func TestBothSourcesNameTheTypeWithAHyphenLikeTheRunbook(t *testing.T) {
	both(t, map[string]map[string]string{"client-secret": {"k1": "secret-value-0123456789"}}, func(t *testing.T, s source) {
		got, err := s.Keys(context.Background(), "client-secret")
		if err != nil || string(got["k1"]) != "secret-value-0123456789" {
			t.Fatalf("client-secret not found: %v", err)
		}
	})
}

func TestBothSourcesHandOpaqueKeysOverVerbatim(t *testing.T) {
	both(t, map[string]map[string]string{"client-secret": {"ABC123DEFG": pem}}, func(t *testing.T, s source) {
		got, err := s.Keys(context.Background(), "client-secret")
		if err != nil {
			t.Fatal(err)
		}
		want := pem
		if _, isFile := s.(*File); isFile {
			want = strings.TrimSuffix(pem, "\n") // a file's final line feed is tolerated and dropped
		}
		if string(got["ABC123DEFG"]) != want {
			t.Fatalf("opaque key changed: %q", got["ABC123DEFG"])
		}
	})
}

func TestBothSourcesRefuseAMalformedSymmetricKeyWithoutQuotingIt(t *testing.T) {
	good := text32(5)
	bad := map[string]string{
		"too short":                 base64.StdEncoding.EncodeToString(key32(5)[:31]),
		"too long":                  base64.StdEncoding.EncodeToString(append(key32(5), 0)),
		"url alphabet":              strings.NewReplacer("+", "-", "/", "_").Replace(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0xff, 0xbf}, 11)[:32])),
		"no padding":                strings.TrimRight(good, "="),
		"raw bytes":                 string(key32(5)),
		"hex":                       strings.Repeat("ab", 32),
		"empty":                     "",
		"surrounding space":         " " + good,
		"embedded line feed":        good[:20] + "\n" + good[20:],
		"non-canonical trailing":    nonCanonical(good),
		"two keys in one":           good + good,
		"trailing text after a key": good + "x",
	}
	for name, val := range bad {
		both(t, map[string]map[string]string{"token": {"k1": val}}, func(t *testing.T, s source) {
			_, err := s.Keys(context.Background(), "token")
			if err == nil {
				t.Fatalf("%s: accepted", name)
			}
			if !errors.Is(err, ErrBadKey) {
				t.Fatalf("%s: err = %v, want ErrBadKey", name, err)
			}
			for _, leak := range []string{val, good, strings.Repeat("ab", 32)} {
				if leak != "" && strings.Contains(err.Error(), leak) {
					t.Fatalf("%s: the error quotes the value", name)
				}
			}
		})
	}
}

func TestBothSourcesRefuseABadKeyId(t *testing.T) {
	for _, kid := range []string{"a.b", "a b", strings.Repeat("a", 33)} {
		both(t, map[string]map[string]string{"token": {kid: text32(1)}}, func(t *testing.T, s source) {
			if _, err := s.Keys(context.Background(), "token"); !errors.Is(err, ErrBadKID) {
				t.Fatalf("kid %q: err = %v, want ErrBadKID", kid, err)
			}
		})
	}
}

func TestBothSourcesSayNoKeysWhenThereAreNone(t *testing.T) {
	both(t, map[string]map[string]string{"link": {"k1": text32(1)}}, func(t *testing.T, s source) {
		_, err := s.Keys(context.Background(), "token")
		if !errors.Is(err, ports.ErrNoKeys) {
			t.Fatalf("err = %v, want ErrNoKeys", err)
		}
	})
}

func TestBothSourcesRefuseAMalformedKeyType(t *testing.T) {
	both(t, map[string]map[string]string{"token": {"k1": text32(1)}}, func(t *testing.T, s source) {
		for _, typ := range []string{"", "Token", "../token", "token/..", "a_b", "-a", "a-", "a--b", strings.Repeat("a", 65), "tick\x00et"} {
			if _, err := s.Keys(context.Background(), typ); !errors.Is(err, ErrBadKeyType) {
				t.Errorf("type %q: err = %v, want ErrBadKeyType", typ, err)
			}
		}
	})
}

func TestEnvDoesNotConfuseTypesWhoseNamesShareAPrefix(t *testing.T) {
	s := envSource(
		EnvPrefix+"CLIENT__k1=one",
		EnvPrefix+"CLIENT_SECRET__k1=two",
		EnvPrefix+"CLIENT_SECRET__k2=three",
	)
	got, err := s.Keys(context.Background(), "client-secret")
	if err != nil || len(got) != 2 || string(got["k1"]) != "two" {
		t.Fatalf("client-secret keys = %d entries, err %v", len(got), err)
	}
	got, err = s.Keys(context.Background(), "client")
	if err != nil || len(got) != 1 {
		t.Fatalf("client keys = %d entries, err %v", len(got), err)
	}
}

func TestEnvRefusesTheSameVariableTwice(t *testing.T) {
	s := envSource(EnvPrefix+"TOKEN__k1="+text32(1), EnvPrefix+"TOKEN__k1="+text32(2))
	if _, err := s.Keys(context.Background(), "token"); !errors.Is(err, ErrBadKID) {
		t.Fatalf("err = %v, want ErrBadKID", err)
	}
}

func TestEnvKeepsTheKidCaseAndIgnoresOtherVariables(t *testing.T) {
	s := envSource(EnvPrefix+"TOKEN__Ab_1="+text32(1), "VB_KEY_TOKEN="+text32(2), "XVB_KEY_TOKEN__k9="+text32(3))
	got, err := s.Keys(context.Background(), "token")
	if err != nil || len(got) != 1 || got["Ab_1"] == nil {
		t.Fatalf("got %d entries, err %v", len(got), err)
	}
}

func TestEnvReturnsCopiesTheCallerMayWipe(t *testing.T) {
	s := envSource(EnvPrefix + "TOKEN__k1=" + text32(1))
	a, _ := s.Keys(context.Background(), "token")
	for i := range a["k1"] {
		a["k1"][i] = 0
	}
	b, _ := s.Keys(context.Background(), "token")
	if !bytes.Equal(b["k1"], key32(1)) {
		t.Fatal("wiping a returned key changed the source")
	}
}

func TestFileToleratesOneFinalLineFeedAndNothingElse(t *testing.T) {
	for name, content := range map[string]string{"lf": text32(1) + "\n", "crlf": text32(1) + "\r\n", "none": text32(1)} {
		s := fileSource(t, map[string]string{"token/k1": content})
		if _, err := s.Keys(context.Background(), "token"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := fileSource(t, map[string]string{"token/k1": text32(1) + "\n\n"})
	if _, err := s.Keys(context.Background(), "token"); !errors.Is(err, ErrBadKey) {
		t.Errorf("two line feeds: err = %v, want ErrBadKey", err)
	}
}

func TestFileIgnoresDotEntriesAndRefusesOtherStrays(t *testing.T) {
	s := fileSource(t, map[string]string{"token/k1": text32(1), "token/..data/k1": "ignored", "token/.hidden": "ignored"})
	if got, err := s.Keys(context.Background(), "token"); err != nil || len(got) != 1 {
		t.Fatalf("dot entries not ignored: %d entries, %v", len(got), err)
	}
	s = fileSource(t, map[string]string{"token/k1": text32(1), "token/sub/k2": text32(2)})
	if _, err := s.Keys(context.Background(), "token"); !errors.Is(err, ErrBadKey) {
		t.Fatalf("a directory among the keys: err = %v, want ErrBadKey", err)
	}
}

func TestFileRefusesAKeyFileThatGroupOrOthersCanRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report POSIX permission bits")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "token"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "token", "k1")
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o660, 0o666} {
		if err := os.WriteFile(p, []byte(text32(1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		s, _ := NewFile(root)
		if _, err := s.Keys(context.Background(), "token"); !errors.Is(err, ErrInsecureFile) {
			t.Errorf("mode %o: err = %v, want ErrInsecureFile", mode, err)
		}
	}
	for _, mode := range []os.FileMode{0o400, 0o600} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		s, _ := NewFile(root)
		if _, err := s.Keys(context.Background(), "token"); err != nil {
			t.Errorf("mode %o refused: %v", mode, err)
		}
	}
}

func TestFileFollowsALinkInsideTheRootAndRefusesOneLeavingIt(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	dir := filepath.Join(root, "token")
	if err := os.MkdirAll(filepath.Join(dir, "..data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "..data", "k1"), []byte(text32(1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..data", "k1"), filepath.Join(dir, "k1")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	s, _ := NewFile(root)
	if got, err := s.Keys(context.Background(), "token"); err != nil || len(got) != 1 {
		t.Fatalf("a link inside the root: %d entries, %v", len(got), err)
	}

	if err := os.WriteFile(filepath.Join(outside, "k2"), []byte(text32(2)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "k2"), filepath.Join(dir, "k2")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if _, err := s.Keys(context.Background(), "token"); err == nil {
		t.Fatal("a link that leaves the key directory was followed")
	}
}

func TestNewFileRefusesAMissingDirectory(t *testing.T) {
	if _, err := NewFile(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("a missing directory was accepted")
	}
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFile(f); err == nil {
		t.Fatal("a plain file was accepted as the key directory")
	}
}

func TestFileSeesAKeyAddedAfterTheFirstRead(t *testing.T) {
	// A rotation adds a file; the source reads the directory on every call.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "token"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(kid string, b byte) {
		if err := os.WriteFile(filepath.Join(root, "token", kid), []byte(text32(b)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("k1", 1)
	s, _ := NewFile(root)
	if got, _ := s.Keys(context.Background(), "token"); len(got) != 1 {
		t.Fatal("first read wrong")
	}
	write("k2", 2)
	if got, _ := s.Keys(context.Background(), "token"); len(got) != 2 {
		t.Fatal("a rotation was not seen")
	}
}
