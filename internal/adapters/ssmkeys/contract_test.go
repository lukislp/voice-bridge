package ssmkeys

import (
	"encoding/base64"
	"testing"

	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/internal/portstest"
)

// TestSourceIsAKeySource runs the shared contract of the key port (ADR 0001, section 2, rule 7).
// The fake serves scripted pages, so the adapter below scripts one identical page per call the
// contract announces.
func TestSourceIsAKeySource(t *testing.T) {
	scripted := func(t *testing.T, calls int, params ...param) ports.KeySource {
		f := newFake(t)
		for range calls {
			f.push(page("", params...))
		}
		return f.source(t, newEnv(defaultCreds), allTypes())
	}
	portstest.KeySourceContract(t, portstest.KeySourceAdapter{
		New: func(t *testing.T, keyType string, kids map[string][]byte, calls int) ports.KeySource {
			var params []param
			for kid, k := range kids {
				params = append(params, secure(pname(keyType, kid), base64.StdEncoding.EncodeToString(k)))
			}
			return scripted(t, calls, params...)
		},
		NewMalformed: func(t *testing.T, keyType, kid, value string, calls int) ports.KeySource {
			return scripted(t, calls, secure(pname(keyType, kid), value))
		},
	})
}
