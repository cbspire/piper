# Contributing

You need Go 1.27, Node.js 24, pnpm 12, and Chrome or Chromium.

```bash
make web build     # frontend, then bin/piper with the frontend embedded
make test-short    # no browser needed
make test          # with a browser
make check         # everything CI checks except Docker, govulncheck and the audit
```

For the frontend, run `./bin/piper serve` and `pnpm dev` in `web/`.

- Read [docs/architecture.md](docs/architecture.md) first. It says which package may import which.
- A change in behaviour comes with a test. Tests that start a browser skip with `-short`.
- Tests use local fixtures, never a live website.
- Use `https://reference.example` and `https://target.example` in code, tests and docs. Never commit a customer URL, screenshot or report.
- Changing the JSON report means changing `SchemaVersion` and [docs/report-schema.md](docs/report-schema.md).
- Small commits with a message that says why. Versions are plain semantic versions, such as `0.1.0`.
