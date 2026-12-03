package ssmkeys

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func lit(s string) []byte {
	b, _ := json.Marshal(s)
	return b
}

func TestSymmetricValueIsStandardBase64OfExactly32Bytes(t *testing.T) {
	key, enc := symKey(9)
	zeros := base64.StdEncoding.EncodeToString(make([]byte, 32))
	badPadBits := []byte(zeros)
	badPadBits[42] = 'B' // the last data character carries two bits that must be zero
	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"32 bytes", enc, true},
		{"one trailing newline (openssl output)", enc + "\n", true},
		{"one trailing CRLF", enc + "\r\n", true},
		{"two trailing newlines", enc + "\n\n", false},
		{"trailing space", enc + " ", false},
		{"leading newline", "\n" + enc, false},
		{"leading space", " " + enc, false},
		{"interior newline", enc[:20] + "\n" + enc[20:], false},
		{"31 bytes", base64.StdEncoding.EncodeToString(make([]byte, 31)), false},
		{"33 bytes", base64.StdEncoding.EncodeToString(make([]byte, 33)), false},
		{"0 bytes", "", false},
		{"1 byte", "AA==", false},
		{"64 bytes", base64.StdEncoding.EncodeToString(make([]byte, 64)), false},
		{"url-safe alphabet", strings.NewReplacer("+", "-", "/", "_").Replace(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0xff}, 16))), false},
		{"raw url encoding without padding", base64.RawStdEncoding.EncodeToString(key), false},
		{"non-zero padding bits", string(badPadBits), false},
		{"hex instead of base64", strings.Repeat("ab", 32), false},
		{"quoted", `"` + enc + `"`, false},
		{"NUL inside", enc[:10] + "\x00" + enc[11:], false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeValue(lit(tt.in), formatSymmetric)
			if tt.ok {
				if err != nil || !bytes.Equal(got, key) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || got != nil {
				t.Fatalf("accepted %q", tt.in)
			}
		})
	}
}

func TestSymmetricKeyOf31Or33BytesIsRefusedThroughKeys(t *testing.T) {
	for _, n := range []int{31, 33} {
		f := newFake(t)
		raw := make([]byte, n)
		f.push(page("", secure(pname("token", "a"), base64.StdEncoding.EncodeToString(raw))))
		s := f.source(t, newEnv(defaultCreds), []string{"token"})
		if _, err := s.Keys(t.Context(), "token"); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%d bytes: err = %v", n, err)
		}
	}
}

func TestOpaqueValueIsHandedOverByteForByte(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{"plain text", "s3cret-Text/with+chars==", "s3cret-Text/with+chars==", true},
		{"one trailing line feed", "abc\n", "abc", true},
		{"one trailing CR LF", "abc\r\n", "abc", true},
		{"interior line feed kept", "a\nb", "a\nb", true},
		{"two trailing line feeds keep one", "abc\n\n", "abc\n", true},
		{"empty", "", "", false},
		{"only a line feed", "\n", "", false},
		{"too big", strings.Repeat("a", maxOpaqueBytes+1), "", false},
		{"largest", strings.Repeat("a", maxOpaqueBytes), strings.Repeat("a", maxOpaqueBytes), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeValue(lit(tt.in), formatOpaque)
			if tt.ok {
				if err != nil || string(got) != tt.want {
					t.Fatalf("err = %v got %q", err, got)
				}
				return
			}
			if err == nil || got != nil {
				t.Fatalf("accepted")
			}
		})
	}
}
func TestJSONStringEscapesInValuesAreDecoded(t *testing.T) {
	// The service sends the newlines of a value as \n escapes; \u escapes of ASCII are legal too.
	got, err := unquoteASCII([]byte(`"a\nb\t\"\\\/A~"`))
	if err != nil || string(got) != "a\nb\t\"\\/A~" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{`"é"`, `"😀"`, `"\x41"`, `"abc\"`, `"\u12"`, `"\u12G4"`, "\"\xc3\xa9\"", "\"a\x01b\"", `abc`, `"`, ``, `null`, `12`} {
		if _, err := unquoteASCII([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSanitizeCode(t *testing.T) {
	for in, want := range map[string]string{
		"AccessDeniedException":                           "AccessDeniedException",
		"com.amazon.coral.service#ThrottlingException":    "ThrottlingException",
		"ThrottlingException:http://internal.amazon.com/": "ThrottlingException",
		"aws.protocoltests#X:http://y":                    "X",
		"":                                                "",
		"Bad Code":                                        "",
		"Evil\nCode":                                      "",
		"a/b":                                             "",
		strings.Repeat("a", 65):                           "",
		strings.Repeat("a", 600):                          "",
		"#":                                               "",
		":x":                                              "",
	} {
		if got := sanitizeCode(in); got != want {
			t.Errorf("sanitizeCode(%q) = %q, want %q", clip(in), got, want)
		}
	}
}

func TestErrorSentinelsMatchByKindOnly(t *testing.T) {
	e := serviceError(400, "ThrottlingException")
	if !errors.Is(e, ErrThrottled) || errors.Is(e, ErrAccessDenied) || errors.Is(e, errors.New("x")) {
		t.Fatal("errors.Is does not match by kind")
	}
	if Retryable(errors.New("plain")) || Retryable(nil) {
		t.Error("a foreign error is retryable")
	}
	for k := KindInvalidConfig; k <= KindInvalidKey; k++ {
		if k.String() == "unknown" {
			t.Errorf("kind %d has no name", k)
		}
	}
}
