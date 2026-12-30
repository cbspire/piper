# Handoff

State on 30 December 2026. Work was stopped on request, not because it was finished. Read [AGENTS.md](AGENTS.md) and [docs/architecture.md](docs/architecture.md) first; delete this file when its open items are done.

## What works

- `compare`, `show`, `fix`, `screenshot`, `verify`, `list`, `export`, `serve`, `mcp` and `doctor`, and the same engine behind the web interface, the HTTP API and MCP.
- Detection was tried on an authorised pair of real sites, desktop and mobile: a home page and four page types that were not used during development. On those four: 82 to 95% similar, 25 to 65 findings for each viewport, at most one unexplained, 14 to 24 seconds for both viewports. Two of the eight reports were checked by eye against the screenshots, and most of their main causes were right.
- `piper remediate` is written, with tests on local fixtures. **It was never run on a real site.**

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

1. **Ranking.** Findings with a CSS fix come before those without one, so a missing map with almost half of the changed pixels was listed 29th. Order by `impact`, then confidence, then id. Treat "has a fix" as a filter.
2. **Impact of layout causes.** A strip that exists on one side only is not counted for the cause that creates it. A footer that is 400 px taller because of `display: block` instead of `flex` got an impact of 72 pixels.
3. **Missing groups.** A block with a label and five logos was not clearly reported as one missing item.
4. **Duplicates.** A shadow that sits on another element of the header gives two findings. They have one cause.
5. **Tiny findings.** Below about ten pixels, and when they cause nothing else, they belong in `suppressed`.
6. **Fix values.** `align-items: flow-start` appeared in a proposed fix. Check that it is a real computed value, and write `flex-start` or `start` in patches.
7. **Map tiles.** `mix-blend-mode` on the tiles of a map was ranked high. It is the state of the map, not a style to correct.
8. **Selector safety is per page.** `compare` calls a selector safe after looking at the captured page only. Generic utility classes may be used differently elsewhere; `remediate` with several pages is the check for that.
9. **Possibly unstable tests.** `TestContentThatChangesBetweenVisits` failed now and then, and the cause was not found.
10. **Windows.** Because of a bug in Go 1.27 ([golang/go#81238](https://github.com/golang/go/issues/81238)), a nil dereference inside Piper can end the whole process on Windows instead of becoming an error of one comparison. Update Go when it is fixed.
11. **Chrome contacts Google by itself.** In a test run on local pages, connections to `www.google.com`, `accounts.google.com`, `www.gstatic.com` and `clients2.google.com` went through the proxy, although no page asked for them. What they carry was not examined. The README says that Piper sends nothing to third parties: turn these requests off, or correct the README. They cannot simply be blocked by host, because compared pages may use the same hosts.

Points 1 to 7 are in `internal/analyze`. None of them was started.

## Web interface redesign

This branch has the earlier interface, which works. A redesign with Radix and shadcn-style components (new workspace, command palette, light and dark themes) is on the branch `web-redesign-wip`. Typecheck, lint and build pass there, and 53 of 57 tests. The four failures are in `web/test/screens.test.tsx`:

- finds every action in the command palette
- opens the keyboard help and remembers the theme
- opens unmatched elements in the inspector
- shows only the selected box at first, previews from the list, and has three states

It was not checked whether the tests or the interface are wrong. Narrow screens and accessibility were not reviewed.

## Next steps

1. Do points 1 to 7, each with a fixture.
2. Run `piper remediate` on an authorised pair: build the patch on some pages, pass others with `--validate-page`, on desktop and mobile. Run it twice and compare the patches.
3. Finish and merge the redesign.
4. Have the code and its security reviewed by someone who did not write it. That has not happened.

## Decisions to respect

- Pixels detect; DOM and CSS only explain. No AI. The compared sites are never changed.
- Detection and verification are separate steps. A cause is `confirmed` only after a measurement.
- The goal is the smallest set of safe CSS changes with the greatest visual improvement: outer causes first, narrow selectors, and no framework-wide selector without checking its scope.
- Real sites are used only with permission. Their addresses, texts and reports never enter this repository, which is public.
- No licence has been chosen. Do not add one, publish a release or deploy without approval.
