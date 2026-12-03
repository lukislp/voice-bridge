package awsrotate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukislp/voice-bridge/internal/adapters/internal/sigv4"
	"github.com/lukislp/voice-bridge/internal/rotation"
	"github.com/lukislp/voice-bridge/internal/rotationports"
)

// Test credentials (TEST ONLY): AWS's documentation placeholders.
var testCreds = Credentials{ //nolint:gosec // G101: documentation placeholders, TEST ONLY
	AccessKeyID:     "AKIDEXAMPLE",
	SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
	SessionToken:    "session-token-for-tests-0123456789",
}

type staticCreds struct{ c Credentials }

func (s staticCreds) Credentials(context.Context) (Credentials, error) { return s.c, nil }

// request is what the fake saw, after it verified the signature.
type request struct {
	method, path, target, service, region string
	form                                  url.Values
	body                                  []byte
	session                               string
}

type fake struct {
	mu      sync.Mutex
	t       *testing.T
	seen    []request
	handler func(r request) (int, string, map[string]string)
	secrets map[string]string // access key id -> secret, for verifying signatures
	srv     *httptest.Server
}

func newFake(t *testing.T, handler func(r request) (int, string, map[string]string)) *fake {
	f := &fake{t: t, handler: handler, secrets: map[string]string{testCreds.AccessKeyID: testCreds.SecretAccessKey}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) client(t *testing.T) *Client {
	t.Helper()
	pool := f.srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	c, err := NewClient(staticCreds{testCreds}, WithTestEndpoint(f.srv.URL, pool))
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Date(2027, 3, 1, 3, 17, 0, 0, time.UTC) }
	return c
}

// serve verifies the SigV4 signature by signing the same request again with the secret of the
// key id named in it.
func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	auth := r.Header.Get("Authorization")
	cred, _, _ := strings.Cut(strings.TrimPrefix(auth, sigv4.Algorithm+" Credential="), ",")
	parts := strings.Split(cred, "/")
	if len(parts) != 5 {
		http.Error(w, "no auth", http.StatusForbidden)
		return
	}
	keyID, region, service := parts[0], parts[2], parts[3]
	f.mu.Lock()
	secret, known := f.secrets[keyID]
	f.mu.Unlock()
	at, _ := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	headers := map[string]string{}
	for _, h := range []string{"content-type", "x-amz-target"} {
		if v := r.Header.Get(h); v != "" {
			headers[h] = v
		}
	}
	session := r.Header.Get("X-Amz-Security-Token")
	want, err := sigv4.Sign(sigv4.Request{Method: r.Method, Host: r.Host, Path: r.URL.EscapedPath(), Query: r.URL.Query(), Headers: headers, Body: body},
		sigv4.Scope{Region: region, Service: service, Time: at},
		sigv4.Credentials{AccessKeyID: keyID, SecretAccessKey: secret, SessionToken: session})
	if !known || err != nil || want.Authorization != auth {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<ErrorResponse><Error><Code>SignatureDoesNotMatch</Code><Message>secret detail</Message></Error></ErrorResponse>`))
		return
	}
	req := request{method: r.Method, path: r.URL.Path, target: r.Header.Get("X-Amz-Target"), service: service, region: region, body: body, session: session}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		req.form, _ = url.ParseQuery(string(body))
	}
	f.mu.Lock()
	f.seen = append(f.seen, req)
	f.mu.Unlock()
	status, out, hdr := f.handler(req)
	for k, v := range hdr {
		w.Header().Set(k, v)
	}
	w.WriteHeader(status)
	_, _ = w.Write([]byte(out))
}

func (f *fake) last() request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[len(f.seen)-1]
}

func TestKeyStore(t *testing.T) {
	var puts []map[string]any
	pages := 0
	f := newFake(t, func(r request) (int, string, map[string]string) {
		switch r.target {
		case "AmazonSSM.DescribeParameters":
			var req struct {
				ParameterFilters []struct {
					Key, Option string
					Values      []string
				}
				NextToken string
			}
			_ = json.Unmarshal(r.body, &req)
			if len(req.ParameterFilters) != 1 || req.ParameterFilters[0].Key != "Path" || req.ParameterFilters[0].Option != "OneLevel" || req.ParameterFilters[0].Values[0] != "/voice-bridge/app/token" {
				return 400, `{"__type":"ValidationException"}`, nil
			}
			pages++
			if req.NextToken == "" {
				return 200, `{"Parameters":[{"Name":"/voice-bridge/app/token/20261130-1","Type":"SecureString"}],"NextToken":"t2"}`, nil
			}
			return 200, `{"Parameters":[{"Name":"/voice-bridge/app/token/2027030404-1","Type":"SecureString"}]}`, nil
		case "AmazonSSM.PutParameter":
			var m map[string]any
			if err := json.Unmarshal(r.body, &m); err != nil {
				return 400, "", nil
			}
			puts = append(puts, m)
			if m["Name"] == "/voice-bridge/app/token/20261130-1" {
				return 400, `{"__type":"com.amazonaws.ssm#ParameterAlreadyExists","message":"exists"}`, nil
			}
			return 200, `{"Version":1,"Tier":"Standard"}`, nil
		case "AmazonSSM.DeleteParameter":
			return 400, `{"__type":"ParameterNotFound"}`, map[string]string{"X-Amzn-ErrorType": "ParameterNotFound:http://internal.amazon.com/coral/com.amazonaws.ssm/"}
		}
		return 400, "", nil
	})
	ks, err := NewKeyStore(f.client(t), "/voice-bridge/app")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	kids, err := ks.Kids(ctx, "eu-west-1", rotation.Token)
	if err != nil || len(kids) != 2 || kids[1] != "2027030404-1" || pages != 2 {
		t.Fatalf("kids = %v, %v, pages %d", kids, err, pages)
	}
	if f.last().region != "eu-west-1" || f.last().service != "ssm" || f.last().session != testCreds.SessionToken {
		t.Error("signed for the wrong region or service, or without the session token")
	}
	value := []byte("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	if err := ks.PutKey(ctx, "eu-west-1", rotation.Link, "2027030404-1", value); err != nil {
		t.Fatal(err)
	}
	got := puts[0]
	if got["Name"] != "/voice-bridge/app/link/2027030404-1" || got["Type"] != "SecureString" || got["Overwrite"] != false || got["Value"] != string(value) || len(got) != 5 {
		t.Fatalf("put body = %v", got)
	}
	err = ks.PutKey(ctx, "eu-west-1", rotation.Token, "20261130-1", value)
	if !errors.Is(err, rotationports.ErrKeyExists) || strings.Contains(err.Error(), string(value)) {
		t.Fatalf("an existing kid: %v", err)
	}
	if err := ks.DeleteKey(ctx, "eu-west-1", rotation.Token, "20261130-1"); err != nil {
		t.Fatalf("a missing parameter must count as deleted: %v", err)
	}
	for _, bad := range []func() error{
		func() error { return ks.PutKey(ctx, "eu-west-1", "client-secret", "k1", value) },
		func() error { return ks.PutKey(ctx, "eu-west-1", rotation.Token, "../x", value) },
		func() error {
			return ks.PutKey(ctx, "eu-west-1", rotation.Token, "k1", []byte(`"},"Overwrite":true,"x":"`))
		},
		func() error { return ks.DeleteKey(ctx, "eu-west-1", "client-secret", "k1") },
		func() error { _, err := ks.Kids(ctx, "eu-west-1", "client-secret"); return err },
		func() error { _, err := ks.Kids(ctx, "nowhere", rotation.Token); return err },
	} {
		if bad() == nil {
			t.Error("an invalid request was sent")
		}
	}
	if len(puts) != 2 {
		t.Errorf("%d put requests reached the fake, want 2", len(puts))
	}
}

func TestKeyStoreRefusesOddListings(t *testing.T) {
	for name, page := range map[string]string{
		"a nested name":  `{"Parameters":[{"Name":"/voice-bridge/app/token/a/b","Type":"SecureString"}]}`,
		"another path":   `{"Parameters":[{"Name":"/voice-bridge/other/token/k1","Type":"SecureString"}]}`,
		"a plain string": `{"Parameters":[{"Name":"/voice-bridge/app/token/k1","Type":"String"}]}`,
		"a loop":         `{"Parameters":[],"NextToken":"same"}`,
	} {
		f := newFake(t, func(request) (int, string, map[string]string) { return 200, page, nil })
		ks, _ := NewKeyStore(f.client(t), "/voice-bridge/app")
		if _, err := ks.Kids(context.Background(), "eu-west-1", rotation.Token); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestKeyStoreErrorsCarryNoMessage(t *testing.T) {
	f := newFake(t, func(request) (int, string, map[string]string) {
		return 400, `{"__type":"AccessDeniedException","message":"User arn:aws:sts::123456789012:assumed-role/x is not authorized"}`, nil
	})
	ks, _ := NewKeyStore(f.client(t), "/voice-bridge/app")
	_, err := ks.Kids(context.Background(), "eu-west-1", rotation.Token)
	if !HasCode(err, "AccessDeniedException") || strings.Contains(err.Error(), "123456789012") || strings.Contains(err.Error(), "authorized") {
		t.Fatalf("err = %v", err)
	}
	// A wrong signature is refused by the fake: the test of the test.
	f.mu.Lock()
	f.secrets[testCreds.AccessKeyID] = "another secret value 0123456789"
	f.mu.Unlock()
	if _, err := ks.Kids(context.Background(), "eu-west-1", rotation.Token); !HasCode(err, "SignatureDoesNotMatch") {
		t.Fatalf("the fake accepted a bad signature: %v", err)
	}
}

func TestAlarm(t *testing.T) {
	f := newFake(t, func(r request) (int, string, map[string]string) {
		if r.form.Get("Action") != "Publish" || r.region != "eu-west-1" || r.service != "sns" {
			return 400, "", nil
		}
		if strings.HasSuffix(r.form.Get("TopicArn"), "missing-alarms") {
			return 404, `<ErrorResponse><Error><Code>NotFound</Code></Error></ErrorResponse>`, nil
		}
		return 200, `<PublishResponse/>`, nil
	})
	a, err := NewAlarm(f.client(t), "arn:aws:sns:eu-west-1:123456789012:voice-bridge-app-alarms")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Publish(context.Background(), "s", "key rotation for app failed in run https://github.com/o/r/actions/runs/1"); err != nil {
		t.Fatal(err)
	}
	if f.last().form.Get("Message") == "" {
		t.Error("no message")
	}
	missing, _ := NewAlarm(f.client(t), "arn:aws:sns:eu-west-1:123456789012:voice-bridge-missing-alarms")
	if err := missing.Publish(context.Background(), "s", "m"); !errors.Is(err, ErrNoTopic) {
		t.Fatalf("a missing topic: %v", err)
	}
	if _, err := NewAlarm(f.client(t), "arn:aws:sns:eu-west-1:1:x"); err == nil {
		t.Error("a bad ARN was accepted")
	}
}

func TestEnvCredentials(t *testing.T) {
	env := map[string]string{EnvAccessKeyID: "AKIDEXAMPLE00000", EnvSecretAccessKey: "secretsecretsecretsecret", EnvSessionToken: "tok-0123456789abcdef"}
	src := NewEnvCredentialsFrom(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	c, err := src.Credentials(context.Background())
	if err != nil || c.SessionToken == "" {
		t.Fatal(err)
	}
	if s := fmt.Sprintf("%v %+v %#v %s", c, c, c, c); strings.Contains(s, "secretsecret") || strings.Contains(s, "tok-") {
		t.Fatalf("credentials print: %s", s)
	}
	env[EnvSecretAccessKey] = "short"
	if _, err := src.Credentials(context.Background()); err == nil || strings.Contains(err.Error(), "short") {
		t.Fatalf("err = %v", err)
	}
	delete(env, EnvAccessKeyID)
	if _, err := src.Credentials(context.Background()); err == nil {
		t.Fatal("a missing id was accepted")
	}
}

func TestConfigValidation(t *testing.T) {
	c, _ := NewClient(staticCreds{testCreds})
	if _, err := NewKeyStore(c, "relative"); err == nil {
		t.Error("bad path")
	}
	if _, err := NewClient(nil); err == nil {
		t.Error("no credentials")
	}
	if _, err := NewClient(staticCreds{testCreds}, WithTestEndpoint("http://x", nil)); err == nil {
		t.Error("plain http test endpoint")
	}
	if _, err := NewClient(staticCreds{testCreds}, WithTimeout(0)); err == nil {
		t.Error("zero timeout")
	}
	for in, want := range map[string]string{
		"com.amazonaws.ssm#ParameterNotFound":    "ParameterNotFound",
		"ParameterNotFound:http://internal/x":    "ParameterNotFound",
		"Throttling":                             "Throttling",
		"bad code with spaces and <html> inside": "",
	} {
		if got := cleanCode(in); got != want {
			t.Errorf("cleanCode(%q) = %q", in, got)
		}
	}
}
