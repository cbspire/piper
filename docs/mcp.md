# MCP server

`piper mcp` lets coding agents run comparisons and read the results. It shares the history with the command line and the web interface when they use the same data directory.

## Local command

Most clients start Piper themselves and talk to it on standard input and output:

```json
{
  "mcpServers": {
    "piper": {
      "command": "/absolute/path/to/piper",
      "args": ["mcp", "--allow-internal", "localhost:3000"]
    }
  }
}
```

Leave out `--allow-internal` if you only compare public sites. An agent cannot authorise internal hosts by itself: it gets only the ones listed when Piper started.

For Claude Code:

```bash
claude mcp add piper -- /absolute/path/to/piper mcp --allow-internal localhost:3000
```

## Over HTTP

```bash
PIPER_TOKEN=$(openssl rand -hex 24) piper mcp --http 127.0.0.1:7374
```

The transport is streamable HTTP. A token is always required, also on loopback, and is sent as `Authorization: Bearer <token>`. `--token-file` reads it from a file. Put a TLS proxy in front before using it over a network.

## Tools

| Tool | What it does |
| --- | --- |
| `compare_pages` | Compares two URLs at one viewport. Returns an id, the similarity and the findings with the largest impact |
| `compare_viewports` | The same at up to 8 viewports |
| `get_comparison` | Status and summary of a comparison, or the most recent ones without an id |
| `list_differences` | Findings, those with the largest impact first. Filters: `severity`, `category`, `search`, `fixable` |
| `inspect_difference` | Elements, styles, matched CSS rules, evidence and fix of one finding |
| `get_screenshot` | Part of a stored screenshot as PNG, cropped to a finding, a region or a rectangle |
| `get_remediation` | The CSS proposed for the target with its measured effect |
| `verify_remediation` | Opens the target again, tries CSS temporarily and measures the difference |
| `remediate_site` | Builds one CSS patch measured on several pages and viewports |
| `export_report` | Writes an `html`, `json` or `markdown` report in the data directory and returns its path |

A usual sequence is `compare_pages`, `list_differences`, `inspect_difference` with `get_screenshot`, a change in the code, and `compare_pages` again.

A comparison takes from ten seconds to a few minutes, so give the client a long tool timeout. Agents cannot pass headers or cookies: use `piper compare` for pages behind a login.

Titles, texts and HTML in the answers come from the compared pages. They are untrusted input for the agent.
