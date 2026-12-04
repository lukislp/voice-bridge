# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub's private vulnerability reporting:
<https://github.com/lukislp/voice-bridge/security/advisories/new>

If you cannot use GitHub, email the maintainer at <koerber.lukas@t-online.de> with "SECURITY" in the
subject line instead.

Do not open a public issue, discussion or pull request for a security problem. If you are not sure
whether something is a vulnerability, report it privately anyway.

A useful report has the affected version or commit, how the bridge is deployed, steps to reproduce
and the impact you expect. Never include a real key, client secret, API key or token; if one
leaked, revoke it first.

## What happens after you report

voice-bridge has one maintainer, so these are targets one person can actually meet:

| Step | Target |
| --- | --- |
| Acknowledgement of the report | within **3 days** |
| First assessment (accepted, needs more information, or not a vulnerability, with a CVSS severity) | within **14 days** |
| Fix released for **critical** and **high** severity | within **30 days** of acceptance |
| Fix released for **medium** and **low** severity | within **60 days**, or with the next regular release |

The process:

1. **Triage.** The maintainer reproduces the issue in the private advisory, agrees on a severity
   with the reporter and decides whether it is in scope (below).
2. **Fix.** The fix is developed in the advisory's private fork or on a branch that does not reveal
   the vulnerability. It comes with a regression test ([CONTRIBUTING.md](CONTRIBUTING.md#tests))
   and ships through the normal release pipeline.
3. **CVE and advisory.** For an accepted vulnerability, the maintainer requests a CVE through GitHub
   (GitHub is a CVE Numbering Authority). The advisory is published once the fixed release is out.
4. **Disclosure.** The default is coordinated disclosure: the details go public with the advisory,
   once the fix is released or after 90 days, whichever comes first. A different date can be
   agreed with the reporter.
5. **Credit.** Reporters are credited by name or handle in the advisory, unless they ask not to be.

If a target slips, the reporter is told why and gets a new date. If you get no acknowledgement
within 7 days, comment on the advisory again or send an email.

## Scope

The bridge links a voice-assistant account to a user's own server and forwards requests to it.
**In scope:** anything in this repository that could let a caller obtain or use a token, an
authorization code or a server API key it should not have, read a sealed token, make the bridge
call an address it should refuse (server-side request forgery), answer for a skill id other than
its own, leak a key or user data into a response, a log or a file, or bypass the abuse limits; and
the workflows, infrastructure code and templates of this repository.

**Out of scope here:** vulnerabilities in GitHub, in the voice-assistant platform, in the user's
server software or in a dependency (Dependabot tracks those; report them upstream), and findings
that need an already compromised runner, repository owner account or key.

## Supported versions

Only the latest tagged release and the `main` branch receive security fixes. There are no
maintenance branches.

## Security baseline

- Secrets never go into the repository: `.gitignore` excludes key and environment files, and
  secret scanning with push protection is on.
- Every GitHub Action is pinned to a full commit SHA, workflows start from read-only token
  permissions, and CI runners restrict outbound traffic.
- Dependency review, the OpenSSF Scorecard, `govulncheck` and CodeQL (Go, the TypeScript of the edge Worker and the
  workflows) run on the repository.
