# contract

The `link.v1` contract: what a server must offer so that a voice-bridge skill can link to it (the
built-in OAuth client, the connect and assertion-exchange endpoints, `whoami`, and the time zone in
the version endpoint).

| Contract | What it is |
| --- | --- |
| [`link.v1`](link.v1/README.md) | The server contract (draft): version and time zone, built-in client, connect and exchange, `whoami`, API calls, errors, security rules. |

Nothing is frozen yet. The decisions behind the contract are in
[ADR 0001](../docs/adr/0001-voice-bridge-architecture-and-contract.md); where a contract file and the
ADR disagree, the ADR wins.

This directory is licensed under Apache-2.0 (the rest of the repository is AGPL-3.0-only), so any
server can embed the contract. The licence is set in [`REUSE.toml`](../REUSE.toml).
