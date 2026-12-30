# Architecture

One Go binary. Every interface (command line, web, MCP) calls `internal/engine`.

| Package | Responsibility | May import |
| --- | --- | --- |
| `model` | Shared types and the versioned report | nothing internal |
| `netguard` | Address policy and the forward proxy Chromium goes through | nothing internal |
| `capture` | Chromium process, isolated sessions, screenshots, DOM snapshot, matched rules, temporary CSS | `model`, `netguard`, `cssdiff` (property list) |
| `imaging` | Alignment, pixel comparison, regions, diff and heatmap images | `model` |
| `match` | Pairs equivalent elements of two DOMs | `model` |
| `cssdiff` | Normalises and compares computed styles | `model` |
| `analyze` | Findings, causes, grouping, fixes | `model`, `match`, `cssdiff` |
| `engine` | Orchestration, concurrency limits, verification | all of the above |
| `store` | SQLite history and artifact files | `model` |
| `report` | Text, JSON, Markdown and standalone HTML | `model` |
| `service` | Runs comparisons and verifications and stores their outcome, for every interface | `engine`, `store`, `report` |
| `remediate` | The iterative remediation of several pages | `engine`, `report` |
| `compact` | Short versioned answers for coding agents, shared by the command line and MCP | `engine`, `remediate`, `store`, `report` |
| `server` | HTTP API and embedded web interface | `engine`, `service`, `remediate`, `compact`, `store`, `report` |
| `mcpserver` | MCP tools | `engine`, `service`, `remediate`, `compact`, `store`, `report` |

## Visual first, DOM assisted

Pixels decide what is different. The DOM is read only to explain a difference that was seen. There is no exhaustive DOM or style comparison, and nothing uses AI.

## Pipeline

1. Open both URLs in isolated contexts of one Chromium process, with the same emulation, and stabilise them.
2. Take a full-page screenshot and a DOM snapshot of each. The snapshot is only an index for the next steps.
   With `checkStability` each page is loaded a second time in a new context, and the two visits are compared. The elements that hold content the server changed between them are left out on both sides, and listed in `unstable`.
3. Align the screenshots in vertical bands, compare them, cluster changed pixels in regions. With no regions the comparison ends here.
4. Map each region to elements on both sides: bounding boxes and paint order from the snapshot, browser hit-testing at sample points of the changed area.
5. Match elements semantically inside the regions, their relevant ancestors and the nearby context needed to tell repeated items apart. The rest of the page is not matched.
6. Compare geometry and computed styles of those pairs only. Attribute displacement to the ancestor or sibling that causes it; fold cascades and repetitions.
7. Read matched rules for the responsible elements from the sessions that are still open.

A finding is a root cause, and findings are ordered by impact: the changed pixels that each accounts for. The parts of one missing block are one finding. What a finding explains elsewhere is `suppressed`, as are differences of fewer than ten pixels that move nothing and the state of moving things such as sliders and maps, and the raw clusters of pixels stay in `regions`: the interfaces only count both, and list them on request. A fix whose selector would change elements that are right (`scope.safe` is false) is never tried and never proposed.

The comparison ends here. Verification is a separate step, because it takes longer: it runs on request (`piper verify`, `POST …/verify`, `verify_remediation`), or right after the comparison with the `verify` option.

8. Open the target again, unless its session is still open, and check that it looks as in the stored screenshot. Inject the proposed fixes one after the other and measure the pixel difference. A fix that helps stays applied while the next ones are tried; one that does not is removed, and the alternatives of the finding are tried. Fixes that only change paint are measured on a clip of the page, the others on the whole page. At the end the whole page is measured with all the accepted fixes (`combinedFix`), and again without them to check that it was restored. A time budget (`verifyBudget`) bounds the step. Only this step can turn a probable cause into a confirmed one.

Counts of matched, unmatched and implementation-only elements in a report cover the investigated areas, not the whole page.

## Iterative remediation

`piper remediate` (`internal/remediate`) builds one CSS patch out of fixes that were each measured in the browser. Input: the pages of two URLs, more paths of the same two sites, and viewports. At most 16 pages, counting each viewport, because all of them stay open.

1. Open every page twice, as `checkStability` does, and leave out what changes by itself. Two screenshots without a change give the noise of each page. Compare them: this is the baseline.
2. Merge the root causes of all pages by CSS and order them by the share of changed pixels they account for, summed over the pages, so that the limit cuts the small ones. With the same share: layout before paint, the outermost element first, then the CSS. Each fix of a cause that was measured and refused halves the weight of its alternatives.
3. Take the next cause and its fix, then its alternatives. A fix is never tried when its scope is missing or unsafe, or when its selector is unsafe on another page. It is listed under `skipped`.
   Then read in the documents, without a picture, what the CSS does to the elements it touches. If no element takes the value, try with `!important`. A fix is refused here, and takes no iteration, when no element takes the value, when nothing that is seen moves or changes, or when an element that is like its counterpart in the reference would not be any more, on any page.
4. Apply it after the patch accumulated so far, in the open sessions, and measure the pages it comes from. Without an improvement there, stop here.
5. Measure all the other pages and viewports. Where the result changed, measure once more without the fix: a page can keep a trace of an earlier trial, such as a map that was resized, and that is not the effect of this one.
   Each picture is aligned twice, with the texts that both pages have as they were at first and as they are now, and the alignment with fewer changed pixels counts.
6. Keep it only if no page has more changed pixels, or new differences where there were none, beyond the noise. New differences up to half of what the fix removes are accepted when every text, image and control there, compared at its own place, is as right as before: they are parts that already differed and moved. Otherwise record why, as a `class` with its evidence. A fix that helps at some widths and hurts at others is tried again in a media query between them, with a breakpoint of the site when there is one.
7. After an accepted patch, analyse again the pages it changed: an outer cause resolves or reveals others. What was refused gets another chance if its pages changed since, because two differences in one place can hide each other. Two fixes of the same part of a page that improve their own elements and not the page are tried once together.
8. Stop when nothing is left to try or at `maxIterations` (default 40, at most 500). Limits are counts, not time. `stopReason` says which.
9. Prune: drop each accepted patch that later ones made useless. Then load every page from scratch with the final CSS and compare it with the baseline. If a page is worse the patch is not proposed.

### Speed

Almost all the time goes into the browser, so the rules are about what it is asked for. None of them decides that a fix is good: that takes a picture of every whole page.

- **Pages at the same time.** `--concurrency` (4) pages are probed and measured at once, each in its own context of the one browser process. Fixes are tried one after the other, and what the pages say is put together in the order of the pages, so the number changes the time and not the result. Half as many are loaded at once, so it is also a limit on what the sites have to serve.
- **One change of the stylesheet.** The CSS under test is replaced in one step, so the page settles once and not twice.
- **Pictures that are known.** A picture counts when two in a row are equal. The settled pictures of the last states are remembered as hashes: when the first picture of a place is what that state, or the state without the fix outside of what the fix touches, looked like, there is no second one. A picture that is not as expected is taken until it settles, as always, so a wrong expectation costs time and not correctness.
- **A part is enough to refuse.** The documents before and after a fix give the rows it can touch: boxes, lines and styles that changed, what is inside them where they clip or fade, their shadows, a margin, and the end of a page that changed its height. When that is at most half of the page, only those rows are photographed, by the browser and not cut out of a full picture, put on the picture of the page without the fix, and compared as usual. A fix that does not help there is refused (`partial` in the log). When it looks worse, the same rows are taken once more without the fix, to see that the page still is as it was. A fix that helps, and one whose reach is not known (filters, blending, variables, properties that the snapshot does not hold, a change of the page width), is measured on the whole page. Step 9 loads and measures all the pages in any case.

A site that answers 429 or 503 with `Retry-After` gets that time, up to 30 seconds, twice at most. A page whose style sheets or scripts failed for a reason that can pass is loaded once more.

### Memory

A picture of a long page takes 50 to 80 MB, and a tab with a large page 100 to 500 MB, so few of them are held at a time.

- **Go.** What is kept between two fixes is packed: pictures without loss, the changed pixels as one bit each, and the styles that two documents share once. The pictures of the difference and of the heat are drawn only for a report. The second picture of a page that did not change is the first one. The program collects garbage at 25% growth, unless `GOGC` or `GOMEMLIMIT` are set.
- **The reference is closed.** It never changes, so everything that will be asked about it is read once and its tab is closed (`capture.Still`): the packed picture, the document, the elements at every place, and the rules of the visible elements that differ from their counterpart or have none, at most 400. The edges of all the boxes divide the page in cells, and the browser is asked for the elements at one point of each different kind of cell, about a thousand for a page. On four real pages the answers for 98 to 99% of random points were those of the open page; the rest is shapes that are not boxes. Parts of rules that nodes share are held once. When the rules of another element are needed the page is visited again, and an element is taken from the second visit only when it has the same place, class and style. A validation page needs none of this and closes its reference after the first capture.
- **Tabs.** Only the targets stay open. Validation pages load first, and about half as many pages load at a time as are measured.
- **The browser.** The garbage of a tab is collected after a capture and every fourth stylesheet: a page whose scripts are stopped does not do it by itself. The tiles are composited without the graphics card. Service workers are refused in the page and not with the setting of the browser, which made Chrome 159 load an SVG file again for every icon that uses it.

Validation pages are measured and suggest no fix. The site is never modified: the CSS is only in the temporary browser.

The log (`remediation.json`, schema `piper.remediation/1`) has, for each iteration, the CSS, the similarity before and after on each page and viewport, the findings that are gone or came to light, the regressions and the decision. A refused fix has a `class`: `scope`, `conflict`, `no-effect` and `invisible` are read in the document; `value`, `incomplete`, `elsewhere`, `small`, `invalid` and `unstable` come from the measurement; `unknown` means that the evidence does not say. `patch.css` is the consolidated stylesheet, in the order the patches were accepted.

## HTTP API

JSON. Errors are `{"error": "message"}`.

| Method and path | Result |
| --- | --- |
| `GET /api/health` | `{version, chromium, authRequired}`; `chromium` is a path or empty |
| `POST /api/session` | Body `{token}`; sets the session cookie when a token is configured |
| `POST /api/comparisons` | Body below; `202 {group, comparisons: [Record]}` |
| `GET /api/comparisons?limit=&project=` | `{comparisons: [Record]}`, newest first |
| `GET /api/comparisons/{id}` | `Record` |
| `GET /api/comparisons/{id}/report` | `Report`, `409` while running |
| `GET /api/comparisons/{id}/artifacts/{name}` | PNG |
| `GET /api/comparisons/{id}/export?format=json\|html\|markdown` | Download |
| `POST /api/comparisons/{id}/cancel` | `Record`; also stops a verification |
| `DELETE /api/comparisons/{id}` | `204`, `409` while running or verifying |
| `POST /api/comparisons/{id}/verify` | Body `{findings?: [id], credentials?: Credentials}`; tries the fixes in the background, all of them without `findings`; `202 Record`, `409` when a verification is running |
| `POST /api/comparisons/{id}/findings/{finding}/verify` | Body `{css?, credentials?: Credentials}`; waits and returns the `Verification`. It is stored unless `css` is given. `409` when a verification is running or the target changed since the comparison |
| `POST /api/remediations` | Body `{reference, target, pages?: [path], validatePages?: [path], viewports?: [Viewport], maxIterations?, options?, credentials?}`; runs in the background, `202 Remediation` |
| `GET /api/remediations`, `GET /api/remediations/{id}` | `Remediation`: `{id, reference, target, status, stage, error?, createdAt, result?}`. The last 20 are kept, in memory only |
| `GET /api/remediations/{id}/export?format=css\|json\|markdown` | The patch, the log, or the log for people |
| `POST /api/remediations/{id}/cancel` | Stops it |
| `GET, POST /api/projects`, `DELETE /api/projects/{id}` | `{projects: [Project]}`, `Project` |

Creation body: `{reference, target, project?, viewports: [Viewport], options: Partial<Options>, credentials?: {reference?: Credentials, target?: Credentials}}`. One comparison is made for each viewport; they share `group`. Durations are nanoseconds.

`Record`: `{id, group, project?, reference, target, viewport, status, stage, error?, createdAt, finishedAt?, summary?}` with `status` one of `queued`, `running`, `done`, `failed`, `cancelled`.

While fixes are verified `status` stays `done`, `stage` is `verifying`, and the report can still be read. Then `stage` is empty again and the report is updated, or `error` says why the verification failed. The credentials are those of the target: they are never stored, so they have to be sent again.

`Project`: `{id, name, reference, target, options, createdAt}`.
