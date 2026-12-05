# Contributing to voice-bridge

Thanks for taking the time. voice-bridge is a stateless voice-assistant bridge; it is at phase 0, so
the most useful contributions right now are reviews of the architecture decision in
[`docs/adr/`](docs/adr/) and small, focused fixes.

## How changes get in

The maintainer aims to answer new issues and pull requests within 14 days.

1. Open an issue first for anything bigger than a typo, so the direction can be agreed before you
   spend time on it. Changes to the token format or the `link.v1` contract start as a change to the
   ADR.
2. Fork the repository (or branch, if you have write access) and make your change on a branch.
3. Open a pull request against `main`.
4. `main` is protected: a PR merges only after the required checks are green and a code owner has
   approved. Nobody pushes to `main` directly, not even the maintainer. Commits on `main` carry
   verified signatures: sign yours if you can (SSH or GPG); an unsigned commit from a fork is
   squash-merged by the maintainer after the review, so a missing signature does not block a
   contribution.

## Your first pull request

1. **Fork and clone** the repository and create a feature branch.
2. **Set up:** for documentation changes, optionally
   [markdownlint-cli2](https://github.com/DavidAnson/markdownlint-cli2) and
   [REUSE](https://reuse.software/) for the same checks CI runs. Go tooling arrives with phase 1.
3. **Make your change** and follow the [architecture](docs/adr/0001-voice-bridge-architecture-and-contract.md)
   and the [style](#style).
4. **Run the checks:**

   ```sh
   markdownlint-cli2 "**/*.md"
   reuse lint
   ```

5. **Commit** with a Conventional Commit message and sign off:

   ```sh
   git commit -s -m "docs: describe your change"
   ```

6. **Open a pull request** against `main` and link the related issue.

## What a pull request needs

- **Conventional Commits.** Commit and pull-request titles follow Conventional Commits (`feat:`,
  `fix:`, `docs:`, `ci:`, and so on); they decide whether and how a release is cut. Squash-merge
  keeps the PR title as the commit message.
- **Green checks.** The required check `lint` runs exactly the commands above, plus actionlint.
- **Architecture.** The core knows no app: nothing under `internal/` imports `skills/`, and no app
  name appears there. App code lives in `skills/<app>/` and is wired in `cmd/<app>/` only. CI will
  fail on a violation once the Go code exists.
- **Pin every action by SHA.** New or bumped `uses:` references carry the full commit SHA with the
  human-readable version as a trailing comment, for example
  `uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1`.
- **Say what breaks.** A change to the token format, the profile or the contract affects every
  deployed instance and every existing account link. Describe the migration in the PR body.

## Tests

- **New behaviour comes with tests**, next to the code it changes.
- **Every defect fix comes with a regression test** that fails without the fix. Security fixes
  always get one. Exempt: dependency updates, and fixes without testable behaviour
  (documentation, CI or build configuration); the pull request says why no test was added.
- **Adapters need no network.** Tests use `httptest` and fakes of the ports.

## Style

- **Licence:** there are no per-file headers. [`REUSE.toml`](REUSE.toml) assigns the licence:
  everything is AGPL-3.0-only except `contract/` and `clients/`, which are Apache-2.0. `reuse
  lint` runs in CI; a new directory that needs a different licence gets its own annotation there.
- **Everything:** `.editorconfig` (UTF-8, LF, final newline), English, comments that explain why
  rather than what.

## Pinned versions Dependabot does not update

Dependabot cannot read these, so a person bumps them (check the tools' release pages now and then):

- `TOFU_VERSION`, `TFLINT_VERSION`, `TRIVY_VERSION` in `.github/workflows/infra.yml`
- `GOLANGCI_LINT_VERSION`, `GOVULNCHECK_VERSION`, `ACTIONLINT_VERSION` in `.github/workflows/ci.yml`
- `web_adapter_layer_version` in `infra/modules/aws-lambda-instance/variables.tf` (the Lambda Web Adapter layer)
- the `go` line in `go.mod`

The `hashicorp/aws` provider and `wrangler` are never auto-merged (`.github/lktec-bot.yml`): they run with
credentials later, so a person reviews each update.

## Developer Certificate of Origin

By contributing you certify the [Developer Certificate of Origin 1.1](https://developercertificate.org/):
you wrote the change, or otherwise have the right to submit it under the licence of the files you
change (AGPL-3.0-only, or Apache-2.0 under `contract/` and `clients/`). Sign off every commit with
`git commit -s`. Dependency and bot pull requests are exempt.

## Security issues

Please do not open a public issue for a vulnerability - use the private reporting path described
in [SECURITY.md](SECURITY.md). The [Code of Conduct](CODE_OF_CONDUCT.md) applies to every
interaction in this repository.
