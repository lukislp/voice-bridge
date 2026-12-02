## What and why

<!-- One or two sentences: what changes, and why. Link the issue if there is one. -->

## Checklist

- [ ] Conventional Commit title (`fix:`, `feat:`, `ci:`, `docs:`, ...) - it decides whether a release is cut
- [ ] Tests or a manual verification note for behaviour changes
- [ ] The core knows no app: nothing under `internal/` imports `skills/`, and no app name appears
      there ([ADR 0001](../docs/adr/0001-voice-bridge-architecture-and-contract.md), section 2)
- [ ] No secrets, tokens, API keys or personal data in code, tests or logs
