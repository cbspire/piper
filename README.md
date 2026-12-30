# Piper

Visual differences, actionable fixes.

Piper opens two pages in Chromium, compares them pixel by pixel, and explains what is different in CSS terms: which element, which property, which rule, and the CSS that would correct it. On request it tries the fixes in a temporary browser session and measures whether the difference is gone. It never changes your site, uses no AI, and sends nothing to third parties.

One binary contains the command line, the web interface, the HTTP API and an MCP server for coding agents.

## Requirements

- Chrome, Chromium, Edge or Brave. Piper does not include or download a browser. It searches the usual places; `PIPER_CHROME` or `--chrome` point to another one.
- To build: Go 1.27, Node.js 24 and pnpm 12.

There are no published binaries yet.

## Quick start

```bash
make web build
./bin/piper doctor
./bin/piper compare https://reference.example https://target.example
```

The reference is the page that looks right; the target is the one to correct. `go build -o bin/piper ./cmd/piper` works without Node.js, but the result has no web interface.

## Command line

```bash
# Two viewports, reports and screenshots in a directory
piper compare https://reference.example https://target.example --viewport desktop,mobile --output out

# In CI: fail only when more than 0.5% of the pixels changed
piper compare https://reference.example https://target.example --format json --max-diff 0.5

# Leave out what is expected to differ
piper compare https://reference.example https://target.example --hide '#cookie-banner' --ignore '.advert'

# A site on this machine has to be authorised
piper compare https://reference.example http://localhost:3000 --allow-internal localhost:3000

# History
piper list
piper export ID --format html
piper verify ID f1 --css fix.css

# One CSS patch, checked on several pages
piper remediate https://reference.example https://target.example --page /about --output out
```

| Exit code | Meaning |
| --- | --- |
| 0 | No difference, or within the limits given |
| 1 | Differences over the limits, or `verify` measured no improvement |
| 2 | Wrong arguments |
| 3 | The command failed |
| 130 | Interrupted |

All commands and flags: [docs/cli.md](docs/cli.md). The JSON report: [docs/report-schema.md](docs/report-schema.md).

## Web interface

```bash
piper serve
```

Open http://127.0.0.1:7373. Piper listens on this machine only; another address needs a token.

## Coding agents (MCP)

```json
{
  "mcpServers": {
    "piper": { "command": "/absolute/path/to/piper", "args": ["mcp"] }
  }
}
```

For Claude Code: `claude mcp add piper -- /absolute/path/to/piper mcp`. Tools and HTTP transport: [docs/mcp.md](docs/mcp.md).

## Docker

The image includes Chromium and fonts.

```bash
echo "PIPER_TOKEN=$(openssl rand -hex 24)" > .env
docker compose up --build
```

Open http://127.0.0.1:7373 and enter the token from `.env`. `PIPER_PORT` changes the port. The history is in the `piper_data` volume.

For one comparison without the server:

```bash
make docker
docker run --rm --security-opt seccomp=docker/seccomp.json piper compare https://reference.example https://target.example --no-save
```

The seccomp profile keeps the Chromium sandbox working. Without it Chromium does not start. The reasons, and what to do on Ubuntu hosts, are in [docs/security.md](docs/security.md#docker).

## Limitations

- One page at a time: no crawling, scheduling or approval of differences.
- Alignment is vertical. Blocks in another order are reported as missing and extra.
- `compare` and `verify` measure a fix on one page and one viewport. Use `remediate` to check it on several.
- Content that needs interaction, and sites with bot protection, cannot be captured.
- Pages with little in common give long reports with few useful fixes.

More in [docs/how-it-works.md](docs/how-it-works.md). What is planned: [docs/roadmap.md](docs/roadmap.md).

## Development

```bash
make test-short   # no browser needed
make test         # with a browser
make check        # format, lint, tests, race detector and builds
```

See [CONTRIBUTING.md](CONTRIBUTING.md), [docs/architecture.md](docs/architecture.md) and [SECURITY.md](SECURITY.md).

No licence selected yet.
