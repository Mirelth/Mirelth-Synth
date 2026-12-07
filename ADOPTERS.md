# Adopters

> **Status: no external adopters on record yet.**
> The framework became installable via `go install` for the first time with
> v7.5.1 (2026-09-29); external validation has not started. This file exists so
> that the first real users have a place to be counted — an empty table is
> honest data, not an oversight.

## How to add yourself

Open a PR against this file (or comment on
[discussions](https://github.com/Mirelth/Mirelth-Synth/discussions)) with
one row. Self-report is the only bar — no logo, no permission, no minimum
usage. Anonymous entries ("a fintech team in Singapore") are welcome; what helps
most is the **use case**, not the name.

| Who | Use case | Since | Notes |
|---|---|---|---|
| _(your entry here)_ | | | |

## What we do with this list

- **Version direction.** `/v8` (`v8.0.0`) has been cut as the clean public
  baseline — consolidating API slimming, modular public subpackages
  (`synth/pkg/{core,llm,wasm,a2a}`), 2026 LLM streaming/thinking/caching
  support, concurrent multi-turn AG-UI, and hardened `wazero` WASM isolation.
  Major-version churn is now intentionally frozen until real external
  adopters and production feedback justify breaking evolution (historical
  pre-cut roadmap notes live in
  [`deliverables/gstack/版本路线-7.5.2到8.0-2026-10-10.md`](deliverables/gstack/版本路线-7.5.2到8.0-2026-10-10.md)).
- **Priorities.** Reported pain in the [quickstart path](synth/docs/getting-started/five-minutes.md),
  the [A2A demo](synth/ecosystem/examples/a2a-handoff/), or the API
  surface outranks internal roadmap items at the same severity.
- **Nothing else.** No marketing use without asking you first.

## Issue triage SLA (self-imposed)

| Channel | Target |
|---|---|
| Security reports (see [SECURITY.md](synth/SECURITY.md)) | Acknowledged within 72h |
| Bug reports with a reproducer | Triaged within 7 days |
| Feature requests | Acknowledged within 14 days |

This is a single-maintainer project; the SLA is a commitment to respond, not to
fix on a schedule.
