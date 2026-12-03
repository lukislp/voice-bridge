package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/lukislp/voice-bridge/internal/rotation"
)

// runConfig is the input of `rotate run`. Every value is public configuration; the AWS session
// comes from the environment only.
type runConfig struct {
	App           string
	DryRun        bool
	Force         rotation.Force
	Lead          time.Duration
	Region        string
	KeyPathPrefix string
	SummaryFile   string
	Actions       bool
}

var (
	appPattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{1,23}$`)
	regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]{1,2}$`)
	prefixPattern = regexp.MustCompile(`^(/[A-Za-z0-9_.-]+){1,5}$`)
)

// parseRun reads the flags of `rotate run`. getenv supplies GITHUB_ACTIONS only.
func parseRun(args []string, getenv func(string) string, stderr io.Writer) (runConfig, error) {
	fs := flag.NewFlagSet("rotate run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		cfg       runConfig
		force     = fs.String("force", "none", "rotate now: none, link or token")
		leadHours = fs.Int("lead-hours", 72, "hours between staging a kid and its activation (at least 2; scheduled runs use 72)")
	)
	fs.StringVar(&cfg.App, "app", "", "the app id (required)")
	fs.StringVar(&cfg.Region, "region", "eu-west-1", "the region of the keys")
	fs.BoolVar(&cfg.DryRun, "dry-run", true, "read-only: plan and report, change nothing (default true; pass -dry-run=false to act)")
	fs.StringVar(&cfg.KeyPathPrefix, "key-path-prefix", "/voice-bridge", "the parameter path prefix of the keys")
	fs.StringVar(&cfg.SummaryFile, "summary-file", "", "append the Markdown summary to this file (the workflow passes $GITHUB_STEP_SUMMARY)")
	fs.BoolVar(&cfg.Actions, "github-actions", getenv("GITHUB_ACTIONS") == "true", "emit workflow annotations")
	if err := fs.Parse(args); err != nil {
		return runConfig{}, err
	}
	if fs.NArg() != 0 {
		return runConfig{}, errors.New("rotate run takes no positional arguments")
	}
	var err error
	if cfg.Force, err = rotation.ParseForce(*force); err != nil {
		return runConfig{}, err
	}
	cfg.Lead = time.Duration(*leadHours) * time.Hour
	if cfg.Lead < rotation.MinLead || *leadHours > 24*30 {
		return runConfig{}, fmt.Errorf("lead-hours must be between %d and 720", int(rotation.MinLead/time.Hour))
	}
	switch {
	case !appPattern.MatchString(cfg.App):
		return runConfig{}, errors.New("app is required: 2 to 24 characters of a-z, 0-9 and -, starting with a letter")
	case !regionPattern.MatchString(cfg.Region):
		return runConfig{}, errors.New("region is not a region name")
	case !prefixPattern.MatchString(cfg.KeyPathPrefix):
		return runConfig{}, errors.New("key-path-prefix must be an absolute path without a trailing slash")
	}
	return cfg, nil
}

// policy is the ADR policy with the run's lead.
func (c runConfig) policy() rotation.Policy {
	p := rotation.DefaultPolicy()
	p.Lead = c.Lead
	return p
}

// alertConfig is the input of `rotate alert`.
type alertConfig struct {
	App      string
	TopicARN string
	RunURL   string
}

var runURLPattern = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/actions/runs/[0-9]+(/attempts/[0-9]+)?$`)

func parseAlert(args []string, stderr io.Writer) (alertConfig, error) {
	fs := flag.NewFlagSet("rotate alert", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg alertConfig
	fs.StringVar(&cfg.App, "app", "", "the app id (required)")
	fs.StringVar(&cfg.TopicARN, "alarm-topic-arn", "", "the alarm topic, arn:aws:sns:REGION:ACCOUNT:voice-bridge-APP-alarms (required)")
	fs.StringVar(&cfg.RunURL, "run-url", "", "the failed run's URL (required)")
	if err := fs.Parse(args); err != nil {
		return alertConfig{}, err
	}
	switch {
	case fs.NArg() != 0:
		return alertConfig{}, errors.New("rotate alert takes no positional arguments")
	case !appPattern.MatchString(cfg.App):
		return alertConfig{}, errors.New("app is required")
	case cfg.TopicARN == "":
		return alertConfig{}, errors.New("alarm-topic-arn is required")
	case !runURLPattern.MatchString(cfg.RunURL):
		return alertConfig{}, errors.New("run-url must be a GitHub Actions run URL")
	}
	return cfg, nil
}

// alertText is the fixed alert: no detail beyond the app and the run.
func alertText(c alertConfig) (subject, message string) {
	return fmt.Sprintf("voice-bridge key rotation failed (%s)", c.App),
		fmt.Sprintf("key rotation for %s failed in run %s", c.App, c.RunURL)
}
