# Rules for coding agents

Piper compares two pages visually and explains the differences in CSS terms. Read [docs/architecture.md](docs/architecture.md) before changing code.

- Visual first: pixels decide what is different. Do not add an exhaustive DOM or style comparison.
- Deterministic: the same input gives the same report. No AI, no telemetry, no third-party service.
- A cause is `confirmed` only after its fix was measured in the browser. Never state more than the evidence shows.
- All interfaces go through `internal/engine` and its validation. Keep the import rules of the architecture document.
- Every connection of the browser goes through `internal/netguard`. Do not add a way around it, and never make `--no-sandbox` a default.
- Credentials are never stored, logged or written to a report.
- Never write a real website URL in code, tests or docs. Use `https://reference.example` and `https://target.example`; tests use local fixtures.
- Dependencies stay few. Prefer the standard library.

Before finishing, run `make check`. If a browser is missing, run `make test-short` and say that the browser tests did not run. Do not commit, push, tag or publish unless asked. Do not add a licence.
