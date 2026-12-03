package ssmkeys

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

// FuzzParseResponse feeds arbitrary bytes to the response parser and the value
// decoders. Properties: no panic; a parse error carries one of the two fixed
// texts and never a byte of the input; a decode error never contains the
// decoded text; a decoded symmetric key has exactly 32 bytes.
func FuzzParseResponse(f *testing.F) {
	_, v := symKey(1)
	f.Add([]byte(page("", secure(pname("token", "a"), v)).body))
	f.Add([]byte(page("next", secure(pname("token", "a"), v+"\n")).body))
	f.Add([]byte(page("", secure(pname("client-secret", "K"), "text of a secret")).body))
	f.Add([]byte(`{"Parameters":[{"Value":"A\ud83d"}]}`))
	f.Add([]byte(`{"Parameters":[{"Name":1,"Value":null}],"NextToken":""}`))
	f.Add([]byte(`{"Parameters":null}`))
	f.Add([]byte(`[`))
	f.Add([]byte(``))
	f.Fuzz(func(t *testing.T, data []byte) {
		pg, err := parsePage(data)
		if err != nil {
			msg := err.Error()
			if msg != errMalformed.Error() && msg != "the continuation token is not acceptable" {
				t.Fatalf("parse error text %q", msg)
			}
			return
		}
		for i := range pg.Parameters {
			p := &pg.Parameters[i]
			for _, format := range []keyFormat{formatSymmetric, formatOpaque} {
				text, uerr := unquoteASCII(p.Value)
				key, derr := decodeValue(p.Value, format)
				if derr != nil {
					if uerr == nil && len(text) >= 8 && strings.Contains(derr.Error(), string(text)) {
						t.Fatalf("decode error contains the value")
					}
					continue
				}
				if format == formatSymmetric && len(key) != symmetricKeyLen {
					t.Fatalf("symmetric key of %d bytes", len(key))
				}
				if format == formatOpaque && (len(key) == 0 || len(key) > maxOpaqueBytes) {
					t.Fatalf("opaque key of %d bytes", len(key))
				}
			}
		}
		wipePage(&pg)
		for i := range pg.Parameters {
			if pg.Parameters[i].Value != nil {
				t.Fatal("wipePage left a value")
			}
		}
	})
}

var kidSyntax = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

// FuzzPathAndKidValidation checks the properties that keep a request inside the
// configured sub-path: whatever the configured path, the key type and the name
// the service returns, an accepted value has the exact allowed shape.
func FuzzPathAndKidValidation(f *testing.F) {
	for _, s := range [][3]string{
		{"/voice-bridge/app", "token", "/voice-bridge/app/token/20261201-1"},
		{"/a/../b", "../x", "/a/token/../x"},
		{"/a/*", "*", "/a/token/a/b"},
		{"/a%2Fb", "to\nken", "/a/token/é"},
		{"", "", ""},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, prefix, keyType, name string) {
		if err := validatePrefix(prefix); err == nil {
			if prefix[0] != '/' || strings.HasSuffix(prefix, "/") || strings.Contains(prefix, "//") ||
				strings.Contains(prefix, "/../") || strings.HasSuffix(prefix, "/..") || strings.ContainsAny(prefix, "*%?#\\ \t\r\n\x00") {
				t.Fatalf("accepted path %q", prefix)
			}
			for _, seg := range strings.Split(prefix[1:], "/") {
				if seg == "" || strings.Trim(seg, ".") == "" {
					t.Fatalf("accepted path %q with segment %q", prefix, seg)
				}
			}
			if len(prefix)+1+maxTypeLen+1+maxKIDLen > maxNameLen {
				t.Fatalf("accepted a path too long for a full name: %d", len(prefix))
			}
			if kid, err := kidOf(prefix+"/"+keyType, name); err == nil {
				if name != prefix+"/"+keyType+"/"+kid || !kidSyntax.MatchString(kid) {
					t.Fatalf("kidOf(%q, %q) = %q", prefix+"/"+keyType, name, kid)
				}
			}
		}
		if validKeyType(keyType) && !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(keyType) {
			t.Fatalf("accepted key type %q", keyType)
		}
		if validKID(name) && !kidSyntax.MatchString(name) {
			t.Fatalf("accepted kid %q", name)
		}
		if _, err := ParseKeyTypes(keyType); err == nil && strings.TrimSpace(keyType) == "" {
			t.Fatal("accepted an empty list")
		}
	})
}

// FuzzKeyTypeNeverReachesTheNetworkUnlessAllowed: for any key type that is not
// exactly in the allow-list, Keys makes no request.
func FuzzKeyTypeNeverReachesTheNetworkUnlessAllowed(f *testing.F) {
	for _, s := range []string{"token", "link", "../token", "token/", "", "*", "token\n", "TOKEN"} {
		f.Add(s)
	}
	var calls atomic.Int64
	s, err := New(Config{Region: testRegion, PathPrefix: testPrefix, KeyTypes: []string{"token"}, Credentials: NewEnvCredentialsFrom(newEnv(defaultCreds).lookup)})
	if err != nil {
		f.Fatal(err)
	}
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("no network in this test")
	})}
	f.Fuzz(func(t *testing.T, keyType string) {
		before := calls.Load()
		_, err := s.Keys(context.Background(), keyType)
		if keyType != "token" {
			if calls.Load() != before {
				t.Fatalf("a request was made for key type %q", keyType)
			}
			if !errors.Is(err, ErrKeyTypeNotAllowed) {
				t.Fatalf("key type %q: err = %v", keyType, err)
			}
		}
	})
}
