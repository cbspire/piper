# Handoff

State on 30 December 2026. Work was stopped on request, not because it was finished. Read [AGENTS.md](AGENTS.md) and [docs/architecture.md](docs/architecture.md) first; delete this file when its open items are done.

## What works

- `compare`, `show`, `fix`, `screenshot`, `verify`, `list`, `export`, `serve`, `mcp` and `doctor`, and the same engine behind the web interface, the HTTP API and MCP.
- Detection was tried on an authorised pair of real sites, desktop and mobile: a home page and four page types that were not used during development. On those four: 82 to 95% similar, 25 to 65 findings for each viewport, at most one unexplained, 14 to 24 seconds for both viewports. Two of the eight reports were checked by eye against the screenshots, and most of their main causes were right.
- `piper remediate` was run on an authorised pair: two page types to build the patch and the home page to check it, desktop and mobile. Two runs gave the same patch. With 150 trials it kept 13 fixes and the mean similarity went from 82.6 to 84.4%; the home page, which suggests nothing, got better too. With the default of 40 trials it kept next to nothing. The patch was not looked at by a person, nor tried on other pages of the site.

## Checks

| Check | Result |
| --- | --- |
| `go test -short ./...`, `golangci-lint`, `gofmt`, `go mod tidy -diff` | Pass |
| Web: typecheck, lint, format, tests, build, audit | Pass |
| Browser tests of `capture`, `engine` and `remediate` | Pass |
| Race detector, tests without a browser | Pass. The browser tests were not run with it |
| Docker | Image and smoke test pass, with the Chromium sandbox on |
| GitHub Actions | See the checks of the pull request |

## Known problems, most important first

1. **Selector safety is per page.** `compare` calls a selector safe after looking at the captured page only. Generic utility classes may be used differently elsewhere; `remediate` with several pages is the check for that.
2. **Possibly unstable tests.** `TestContentThatChangesBetweenVisits` failed now and then, and the cause was not found.
3. **Windows.** Because of a bug in Go 1.27 ([golang/go#81238](https://github.com/golang/go/issues/81238)), a nil dereference inside Piper can end the whole process on Windows instead of becoming an error of one comparison. Update Go when it is fixed.
4. **Chrome contacts Google by itself.** In a test run on local pages, connections to `www.google.com`, `accounts.google.com`, `www.gstatic.com` and `clients2.google.com` went through the proxy, although no page asked for them. What they carry was not examined. The README says that Piper sends nothing to third parties: turn these requests off, or correct the README. They cannot simply be blocked by host, because compared pages may use the same hosts.
5. **Impact is an estimate.** Causes that share an area divide its pixels by what they paint, how far they move things and how many rows they add. On a real home page a small missing label came first because it was held responsible for the whole first screen that it moved. The total is never more than what changed, but the share of one cause can be wrong.

6. **`remediate` tries the largest fix late.** Layout comes before paint, whatever the size, so on the real pair the fix with nearly all of the gain, a background colour, was the 86th trial and the default limit of 40 never got there. Order by impact, or raise the limit.
7. **Most proposed fixes fail alone.** On the same pair 73 of 150 made a page worse and helped none, and 36 gave no measurable improvement. Why was not examined.

The seven earlier problems with ranking, layout impact, missing groups, duplicate shadows, tiny findings, `flow-start` and map tiles are fixed. Each has a pair of pages in `internal/fixtures/pages` that fails with the earlier code.

## Web interface

The redesign with Radix and shadcn-style components is merged. All 58 tests pass, with axe checks. It was looked at from 390 to 1600 pixels wide, in light and dark, with the invented data of `web/scripts/mock-api.mjs`, and used with the real server and its content security policy. A comparison in progress was not looked at, and nobody tried it with a screen reader.

## Next steps

1. Settle point 6, then see why so many proposed fixes make a page worse (point 7).
2. Have the code and its security reviewed by someone who did not write it. That has not happened.

## Decisions to respect

- Pixels detect; DOM and CSS only explain. No AI. The compared sites are never changed.
- Detection and verification are separate steps. A cause is `confirmed` only after a measurement.
- The goal is the smallest set of safe CSS changes with the greatest visual improvement: outer causes first, narrow selectors, and no framework-wide selector without checking its scope.
- Real sites are used only with permission. Their addresses, texts and reports never enter this repository, which is public.
- No licence has been chosen. Do not add one, publish a release or deploy without approval.
