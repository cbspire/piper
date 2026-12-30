# JSON report, schema 1.0

`schemaVersion` is `"1.0"`. The minor number grows when fields are added; the major number grows when something can break a consumer. Ignore fields you do not know. The Go source of truth is [`internal/model/report.go`](../internal/model/report.go).

Coordinates are CSS pixels from the top left of the document, unless noted. Pixel counts are device pixels, so a viewport with a pixel ratio of 2 has four times as many. Durations inside `options` are nanoseconds. Lists are always present, possibly empty, except where marked optional.

## Top level

| Field | Content |
| --- | --- |
| `schemaVersion`, `tool`, `browser` | `"1.0"`, `"piper <version>"`, `"Chrome/<version>"` |
| `id`, `group` | Comparison, and the group of comparisons started together, one for each viewport (optional) |
| `createdAt`, `durationMs` | Start time in UTC, and duration |
| `options` | What was asked, without credentials |
| `reference`, `target` | `url`, `finalUrl`, `title`, `capturedAt`, and `width` and `height` of the screenshot in device pixels |
| `summary` | The headline numbers |
| `findings` | The problems worth fixing |
| `combinedFix` | The useful fixes together, and their measured effect (optional, after a verification) |
| `regions` | Clusters of changed pixels. `shift` is a movement that explains one, `soft` marks the same picture compressed or scaled differently |
| `suppressed`, `suppressedTotal` | Differences that are not findings, and why. For debugging, capped (optional) |
| `bands` | How horizontal strips of the reference map to the target. `-1` means the strip is absent on that side |
| `unmatched` | Visible elements without a counterpart, capped |
| `implementation` | Differences in code that do not show in the pixels, capped |
| `ignored` | Areas left out, in reference coordinates |
| `unstable` | Areas left out because they are not the same every time: `side`, `rect` in the coordinates of that side, `selector` and `reason` |
| `warnings` | What makes this comparison less trustworthy |

## `summary`

| Field | Content |
| --- | --- |
| `similarity` | 0 to 1, after vertical alignment |
| `rawSimilarity` | 0 to 1, comparing the same coordinates |
| `changedPixels`, `rawChangedPixels` | After alignment and noise filtering, and before |
| `comparedPixels`, `ignoredPixels` | Size of what was and was not compared |
| `regions`, `findings`, `bySeverity` | Counts; severities are `high`, `medium`, `low`, `info` |
| `matchedElements`, `unmatchedReference`, `unmatchedTarget`, `implementationOnly` | Counts for the investigated areas, not for the whole page |
| `identical` | No changed pixels after the thresholds |

## `findings[]`

The ones with the largest `impact` come first, whether CSS can fix them or not.

| Field | Content |
| --- | --- |
| `id`, `title`, `severity` | `f1`, `f2`, … |
| `category` | `color`, `typography`, `spacing`, `layout`, `content`, `missing` (only in the reference), `extra` (only in the target), `unknown` |
| `regions` | Ids of the regions it accounts for |
| `reference`, `target` | The element on each side: `selector`, `tag`, `role`, `name`, `text`, `html`, `breadcrumb`, `rect`. One is absent for `missing` and `extra` |
| `matchConfidence` | 0 to 1: how sure the pairing of the two elements is |
| `styles` | Computed properties that differ. `visual` is false when the difference cannot be seen |
| `offset` | Target minus reference, relative to the closest matched ancestor (optional) |
| `cause` | See below |
| `fix` | Proposed CSS, with its `verification` (optional) |
| `occurrences` | Other elements with the same cause (optional) |
| `cascaded` | Number of elements displaced only as a consequence |
| `alternatives` | Other candidate fixes for the same pixels, best first (optional) |
| `changedPixels` | Size of the finding |
| `impact` | Changed pixels the cause accounts for, with those suppressed because of it. Causes that share an area divide its pixels, so the impacts together are never more than what changed |
| `fix.scope` | How many elements the selector matches, how many have the difference, and whether it is `safe` on this page |

### `cause.status`

| Value | Meaning |
| --- | --- |
| `confirmed` | The fix was applied in the browser and removed the difference |
| `probable` | Computed styles and geometry agree, but it was not proved |
| `unexplained` | The pixels differ and no CSS difference accounts for it |

`cause.confidence` goes from 0 to 1. `evidence` lists measured facts. `selector` and `property` name what is responsible, which may be an ancestor of the element that looks wrong. `rules` and `referenceRules` hold the matching declarations with stylesheet, line and column when the browser knows them; `declaration` is the one to change.

### `fix.verification.status`

| Value | Meaning |
| --- | --- |
| `resolved` | The area lost at least 95% of its changed pixels and the rest of the page did not get worse |
| `improved` | The area lost at least 10% |
| `unchanged` | Less than that |
| `regressed` | The area or the page has more changed pixels than before |
| `failed` | Nothing reliable could be measured; see `error` |

`beforePixels` and `afterPixels` cover the affected area, `pageBefore` and `pageAfter` the whole page. `improvement` is 1 when the difference is gone, 0 for no effect and negative when it got worse. `restored` tells whether the page went back to its original pixels after the CSS was removed.

## Images

Next to `report.json` there are PNG files in device pixels: `reference.png`, `target.png`, `diff.png` (reference dimmed, changes in red), `heatmap.png` and `mask.png` (white where changed). The last three use reference coordinates.
