# Handoff

State on 30 December 2026. Work was stopped on request, not because it was finished. Read [AGENTS.md](AGENTS.md) and [docs/architecture.md](docs/architecture.md) first; delete this file when its open items are done.

## What works

- `compare`, `show`, `fix`, `screenshot`, `verify`, `list`, `export`, `serve`, `mcp` and `doctor`, and the same engine behind the web interface, the HTTP API and MCP.
- Detection was tried on an authorised pair of real sites, desktop and mobile: a home page and four page types that were not used during development. On those four: 82 to 95% similar, 25 to 65 findings for each viewport, at most one unexplained, 14 to 24 seconds for both viewports. Two of the eight reports were checked by eye against the screenshots, and most of their main causes were right.
- `piper remediate` was run on an authorised pair: two page types to build the patch and the home page to check it, desktop and mobile. With the default of 40 trials it keeps 13 fixes and the mean similarity goes from 87.6 to 90.1%; the version before the study of the refusals, run on the same day, kept 8 and reached 89.7%. Three runs with the same pages gave the same trials and the same patch. No page got worse. One background colour is 80% of the pixels that it fixes. The patch was not looked at by a person, nor tried on other pages of the site.

## Memory and time of `remediate`

The run of the real pair above (six pages counting viewports, 40 trials) on a Mac with an M3 Pro and Chrome 159. Memory is the physical footprint of Piper and all browser processes together, at its highest; every run gave the same trials and the same patch.

| | Runs | Peak, median and range | Piper alone | Time, median and range |
| --- | --- | --- | --- | --- |
| Before, 3 pages at a time (the default then) | 3 | 9.08 GB (8.90 to 9.23) | 4.21 GB | 219 s (215 to 221) |
| Now, 4 pages at a time (the default) | 5 | 2.56 GB (2.51 to 2.62) | 0.81 GB | 230 s (228 to 238) |
| Before, 1 page at a time | 1 | 8.82 GB | 4.22 GB | 358 s |
| Now, 1 page at a time | 1 | 2.21 GB | 0.71 GB | 395 s |
| Now, Chrome Headless Shell 161, 4 pages | 1 | 2.43 GB | 0.81 GB | 227 s |

- The peak is now when the pages open. Half of what is left is the six tabs of the target.
- The time depends on how fast the sites answer. Closing the references and loading fewer pages at a time costs about ten seconds.
- Headless Shell gave the same patch but has no WebGL, so a map or a 3D view can be missing: it can be chosen with `--chrome`, and is not the default.
- One `compare` of the home page, desktop and mobile, four runs each: 4.35 GB before and 2.42 GB now, 17 and 15 seconds. The desktop similarity went from 79.14 to 79.63%, the same in every run of a build, with 96 findings in both. It changed with the service workers: the old setting made the browser load files twice, and one large picture of the target, offered in several files, looks slightly different since. Chrome chose one file or the other for it in two visits with the same settings, so this is the likely reason and not a proven one.
- WebKit and Blood Browser 0.1.13 have no equivalent of `DOMSnapshot.captureSnapshot` and `CSS.getMatchedStylesForNode`, without which a difference can be seen and not explained.

## Checks

| Check | Result |
| --- | --- |
| `go test -short ./...`, `golangci-lint`, `gofmt`, `go mod tidy -diff` | Pass |
| Web: typecheck, lint, format, tests, build, audit | Pass |
| Browser tests of `capture`, `engine` and `remediate` | Pass |
| Race detector, all Go tests | Pass |
| Docker | Image and smoke test pass, with the Chromium sandbox on |
| GitHub Actions | See the checks of the pull request |

## Known problems, most important first

1. **Selector safety is per page.** `compare` calls a selector safe after looking at the captured page only, and `remediate` after looking at the pages it is given. On the real pair one kept selector was the class that a page builder gives to all its widgets: it matched one element on those pages, and will match many on others. Give more pages with `--validate-page`, and read the selectors before using a patch.
2. **Possibly unstable tests.** `TestContentThatChangesBetweenVisits` failed now and then, and the cause was not found.
3. **Windows.** Because of a bug in Go 1.27 ([golang/go#81238](https://github.com/golang/go/issues/81238)), a nil dereference inside Piper can end the whole process on Windows instead of becoming an error of one comparison. Update Go when it is fixed.
4. **Chrome contacts Google by itself.** In a test run on local pages, connections to `www.google.com`, `accounts.google.com`, `www.gstatic.com` and `clients2.google.com` went through the proxy, although no page asked for them. What they carry was not examined. The README says that Piper sends nothing to third parties: turn these requests off, or correct the README. They cannot simply be blocked by host, because compared pages may use the same hosts.
5. **Impact is an estimate.** Causes that share an area divide its pixels by what they paint, how far they move things and how many rows they add. On a real home page a small missing label came first because it was held responsible for the whole first screen that it moved. The total is never more than what changed, but the share of one cause can be wrong.

6. **Two thirds of the trials still fail.** Of 40 trials on the real pair 26 were refused: 8 because elements that were right got worse or new differences appeared elsewhere, 5 right for their own elements and not for the page, 1 invisible, 1 with a wrong value, 1 too small, and 10 without a reason that the evidence supports. Most of those 10 make the elements right in CSS terms and the page worse in pixels. That other differences around them are the reason is a guess: nine combinations made by hand did not improve every page they touched.
7. **Joined fixes have not helped yet.** Two incomplete fixes of one part of a page are tried together. That works in the tests; on the real pair the one trial of this kind was refused.

The seven earlier problems with ranking, layout impact, missing groups, duplicate shadows, tiny findings, `flow-start` and map tiles are fixed. Each has a pair of pages in `internal/fixtures/pages` that fails with the earlier code.

## Web interface

The redesign with Radix and shadcn-style components is merged. All 58 tests pass, with axe checks. It was looked at from 390 to 1600 pixels wide, in light and dark, with the invented data of `web/scripts/mock-api.mjs`, and used with the real server and its content security policy. A comparison in progress was not looked at, and nobody tried it with a screen reader.

## Next steps

1. Prefer selectors that say what an element is over the classes of a framework (point 1), then look at the refusals without a reason (point 6).
2. Have the code and its security reviewed by someone who did not write it. That has not happened.

## Decisions to respect

- Pixels detect; DOM and CSS only explain. No AI. The compared sites are never changed.
- Detection and verification are separate steps. A cause is `confirmed` only after a measurement.
- The goal is the smallest set of safe CSS changes with the greatest visual improvement: the largest impact first, outer causes before inner ones when it is the same, narrow selectors, and no framework-wide selector without checking its scope.
- Real sites are used only with permission. Their addresses, texts and reports never enter this repository, which is public.
- No licence has been chosen. Do not add one, publish a release or deploy without approval.
