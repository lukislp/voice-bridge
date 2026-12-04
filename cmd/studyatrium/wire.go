package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata" // the function has no zone files; skills load the server's zone by name

	"github.com/lukislp/voice-bridge/internal/adapters/alexa"
	"github.com/lukislp/voice-bridge/internal/adapters/httpserver"
	"github.com/lukislp/voice-bridge/internal/adapters/keyrings"
	"github.com/lukislp/voice-bridge/internal/adapters/keys"
	"github.com/lukislp/voice-bridge/internal/adapters/safehttp"
	"github.com/lukislp/voice-bridge/internal/adapters/ssmkeys"
	"github.com/lukislp/voice-bridge/internal/adapters/system"
	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/linking"
	"github.com/lukislp/voice-bridge/internal/ports"
	"github.com/lukislp/voice-bridge/internal/voice"
	"github.com/lukislp/voice-bridge/skills/studyatrium"
)

// Modes of the binary (ADR 0001, section 12: one zip, the mode chosen by an environment
// variable).
const (
	ModeSkill = "skill" // the skill function: the Alexa event path only, the token key only
	ModeLink  = "link"  // the link function: the link endpoints, all keys
	ModeLocal = "local" // both on one listener, for local runs against a test server
)

// Config is the environment of the binary. The names are the ones the infrastructure sets
// (infra/modules/aws-lambda-instance): VB_* for the binary, AWS_LWA_* for the runtime adapter.
type Config struct {
	// Mode is VB_FUNCTION: skill, link or local.
	Mode string
	// Addr is VB_ADDR, the listen address (the runtime adapter forwards to it).
	Addr string
	// KeySource is VB_KEY_SOURCE: env (default), file or ssm.
	KeySource string
	// KeyDir is VB_KEY_DIR, the directory of the file key source.
	KeyDir string
	// KeySSMPath is VB_KEY_SSM_PATH, the parameter path of the ssm key source, for example
	// /voice-bridge/studyatrium.
	KeySSMPath string
	// Region is AWS_REGION, which the function runtime sets; the ssm key source needs it.
	Region string
	// KeyTypes is VB_KEY_TYPES: when set, it must name exactly the key types the mode reads.
	KeyTypes string
	// ProfilePath is VB_PROFILE_PATH: a profile file packaged with the binary; empty uses the
	// profile built into the binary.
	ProfilePath string
	// LinkHost is VB_LINK_HOST: when set, it must equal the profile's link host.
	LinkHost string
	// EventPath is AWS_LWA_PASS_THROUGH_PATH, where the runtime adapter posts the Alexa event.
	EventPath string
}

// Key sources.
const (
	KeySourceEnv  = "env"
	KeySourceFile = "file"
	KeySourceSSM  = "ssm"
)

// configFrom reads the configuration from an environment lookup.
func configFrom(getenv func(string) string) (Config, error) {
	c := Config{
		Mode:        getenv("VB_FUNCTION"),
		Addr:        getenv("VB_ADDR"),
		KeySource:   getenv("VB_KEY_SOURCE"),
		KeyDir:      getenv("VB_KEY_DIR"),
		KeySSMPath:  getenv("VB_KEY_SSM_PATH"),
		Region:      getenv("AWS_REGION"),
		KeyTypes:    getenv("VB_KEY_TYPES"),
		ProfilePath: getenv("VB_PROFILE_PATH"),
		LinkHost:    getenv("VB_LINK_HOST"),
		EventPath:   getenv("AWS_LWA_PASS_THROUGH_PATH"),
	}
	switch c.Mode {
	case ModeSkill, ModeLink, ModeLocal:
	default:
		return Config{}, errors.New("VB_FUNCTION must be skill, link or local")
	}
	if c.Addr == "" {
		c.Addr = ":8080"
	}
	if c.EventPath == "" {
		c.EventPath = alexa.DefaultPath
	}
	if c.KeySource == "" {
		c.KeySource = KeySourceEnv
	}
	switch c.KeySource {
	case KeySourceEnv:
	case KeySourceFile:
		if c.KeyDir == "" {
			return Config{}, errors.New("VB_KEY_SOURCE=file needs VB_KEY_DIR")
		}
	case KeySourceSSM:
		if c.KeySSMPath == "" {
			return Config{}, errors.New("VB_KEY_SOURCE=ssm needs VB_KEY_SSM_PATH")
		}
		if c.Region == "" {
			return Config{}, errors.New("VB_KEY_SOURCE=ssm needs AWS_REGION (the function runtime sets it)")
		}
	default:
		return Config{}, errors.New("VB_KEY_SOURCE must be env, file or ssm")
	}
	if c.KeyTypes != "" && c.KeyTypes != strings.Join(keyTypesOf(c.Mode), ",") {
		return Config{}, fmt.Errorf("VB_KEY_TYPES must be %q for VB_FUNCTION=%s", strings.Join(keyTypesOf(c.Mode), ","), c.Mode)
	}
	return c, nil
}

// keyTypesOf lists the key types a mode reads (ADR 0001, section 4).
func keyTypesOf(mode string) []string {
	if mode == ModeSkill {
		return []string{ports.KeyTypeToken}
	}
	return []string{ports.KeyTypeLink, ports.KeyTypeToken, ports.KeyTypeClientSecret}
}

// Deps are the outside world of the wiring, replaceable in tests.
type Deps struct {
	Environ  func() []string
	Clock    ports.Clock
	Random   io.Reader
	Upstream ports.Upstream
}

// productionDeps returns the real outside world.
func productionDeps() (Deps, error) {
	up, err := safehttp.New(safehttp.Options{Resolver: system.Resolver{}})
	if err != nil {
		return Deps{}, err
	}
	return Deps{Environ: os.Environ, Clock: system.Clock{}, Random: system.Random(), Upstream: up}, nil
}

// loadProfile returns the packaged profile file, or the profile built into the binary.
func loadProfile(c Config) (*core.Profile, error) {
	data := studyatrium.Profile()
	if c.ProfilePath != "" {
		b, err := os.ReadFile(c.ProfilePath)
		if err != nil {
			return nil, errors.New("cannot read the profile file")
		}
		data = b
	}
	return core.ParseProfile(data)
}

// build wires the core, the adapters, the skill and the profile into one handler.
func build(c Config, d Deps) (http.Handler, error) {
	profile, err := loadProfile(c)
	if err != nil {
		return nil, err
	}
	if c.LinkHost != "" && c.LinkHost != profile.LinkHost {
		return nil, errors.New("VB_LINK_HOST does not match the profile's link host")
	}
	var source ports.KeySource = keys.NewEnv(d.Environ)
	switch c.KeySource {
	case KeySourceFile:
		f, err := keys.NewFile(c.KeyDir)
		if err != nil {
			return nil, err
		}
		source = f
	case KeySourceSSM:
		// The source reads the parameters on every call and keeps nothing; the keyrings cache
		// below holds the rings and reloads them (keyrings.DefaultTTL), so a new kid reaches a
		// warm instance without a restart.
		s, err := ssmkeys.New(ssmkeys.Config{
			Region:      c.Region,
			PathPrefix:  c.KeySSMPath,
			KeyTypes:    keyTypesOf(c.Mode),
			Credentials: ssmkeys.NewEnvCredentials(),
		})
		if err != nil {
			return nil, err
		}
		source = s
	}
	need := keyrings.Need{Token: true}
	if c.Mode != ModeSkill {
		need = keyrings.Need{Link: true, Token: true, ClientSecrets: true}
	}
	cache := keyrings.New(source, profile.Instance(), need, d.Clock, 0, 0)
	// The health check loads the keys: see httpserver.Health.
	ready := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, keyrings.FirstLoadTimeout+time.Second)
		defer cancel()
		_, err := cache.KeySet(ctx)
		return err
	}

	mux := http.NewServeMux()
	if c.Mode != ModeLink {
		v, err := voice.New(voice.Config{Profile: profile, Skill: studyatrium.New(), Keys: cache, Upstream: d.Upstream, Clock: d.Clock})
		if err != nil {
			return nil, err
		}
		mux.Handle(c.EventPath, alexa.New(v))
	}
	if c.Mode != ModeSkill {
		l, err := linking.New(linking.Config{Profile: profile, Keys: cache, Upstream: d.Upstream, Clock: d.Clock, Random: d.Random})
		if err != nil {
			return nil, err
		}
		mux.Handle("/", httpserver.New(l, httpserver.WithReady(ready)))
	}
	if c.Mode == ModeSkill {
		mux.Handle(httpserver.PathHealth, httpserver.Health(ready))
	}
	return mux, nil
}

// describe names the configuration without secrets, for an error message.
func describe(c Config) string { return fmt.Sprintf("mode=%s addr=%s", c.Mode, c.Addr) }
