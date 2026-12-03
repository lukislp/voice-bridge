package main

import (
	"io"

	"github.com/lukislp/voice-bridge/internal/adapters/awsrotate"
	"github.com/lukislp/voice-bridge/internal/adapters/ghactions"
	"github.com/lukislp/voice-bridge/internal/adapters/system"
	"github.com/lukislp/voice-bridge/internal/rotationports"
	"github.com/lukislp/voice-bridge/internal/rotator"
)

// environment is what the wiring takes from the host. Tests replace the endpoints with a local
// TLS fake; production uses the real ones.
type environment struct {
	clock    rotationports.Clock
	sleeper  rotationports.Sleeper
	random   io.Reader
	awsCreds awsrotate.CredentialSource
	awsOpts  []awsrotate.Option
}

func productionEnv() environment {
	return environment{clock: system.Clock{}, sleeper: system.Sleeper{}, random: system.Random(), awsCreds: awsrotate.NewEnvCredentials()}
}

type assembly struct {
	rotator *rotator.Rotator
	output  *ghactions.Output
}

// assemble builds the adapters. A dry run gets the reader and, in place of the writer, a
// Refusing that answers every write with an error: it cannot change anything, by construction.
func assemble(cfg runConfig, env environment, stdout io.Writer) (assembly, error) {
	out := ghactions.New(stdout, cfg.Actions)
	client, err := awsrotate.NewClient(env.awsCreds, env.awsOpts...)
	if err != nil {
		return assembly{}, err
	}
	store, err := awsrotate.NewKeyStore(client, cfg.KeyPathPrefix+"/"+cfg.App)
	if err != nil {
		return assembly{}, err
	}
	var writer rotationports.KeyWriter = store
	if cfg.DryRun {
		writer = &rotator.Refusing{}
	}
	r, err := rotator.New(
		rotator.Deps{Clock: env.clock, Sleeper: env.sleeper, Random: env.random, Reporter: out, KeyMetadata: store, KeyWriter: writer},
		rotator.Options{Force: cfg.Force, DryRun: cfg.DryRun, Policy: cfg.policy(), Regions: []string{cfg.Region}},
	)
	if err != nil {
		return assembly{}, err
	}
	return assembly{rotator: r, output: out}, nil
}

var errNoTopic = awsrotate.ErrNoTopic

func buildAlarm(cfg alertConfig, env environment) (*awsrotate.Alarm, error) {
	client, err := awsrotate.NewClient(env.awsCreds, env.awsOpts...)
	if err != nil {
		return nil, err
	}
	return awsrotate.NewAlarm(client, cfg.TopicARN)
}
