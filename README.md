# voice-bridge

A stateless voice-assistant bridge for self-hosted servers of an app.

A voice assistant such as Amazon Alexa talks to exactly one backend per skill,
and that backend belongs to the publisher of the skill. A self-hosted server of
the app therefore cannot be reached by its users' voice assistant on its own.
This bridge closes the gap: it answers the assistant, lets each user link the
skill to their own server, and forwards each request to that server.

## Design goals

- **Stateless.** No database of users, links or servers. Authorization codes
  and tokens are encrypted, authenticated blobs that only the bridge can open.
- **Nothing kept.** No request logs, no backups, nothing written to disk.
- **One codebase, one instance per app.** Each app runs its own deployed
  instance with its own keys; everything app-specific lives in its own skill
  package and configuration.
- **Vendor neutral.** The core is protocol and linking logic behind ports. The
  runtime, the key source and the assistant platform are adapters.

## Status

Phase 0 (foundations). Nothing is deployed yet. The architecture and the
account-linking contract are proposed in
[ADR 0001](docs/adr/0001-voice-bridge-architecture-and-contract.md). The first
instance is the Amazon Alexa skill of StudyAtrium.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md), the [security policy](SECURITY.md) and
the [code of conduct](CODE_OF_CONDUCT.md).

## Licence

The bridge is licensed under [AGPL-3.0-only](LICENSE). Parts meant to be
embedded by other servers are licensed under Apache-2.0; [`REUSE.toml`](REUSE.toml)
states the licence of every file.
