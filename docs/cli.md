# Command line

`piper help` lists the commands and `piper help COMMAND` shows every flag. Flags can come before or after the arguments. Flags that can be repeated say so.

| Command | Purpose |
| --- | --- |
| `piper compare REFERENCE TARGET` | Compare two pages |
| `piper serve` | Start the web interface and its API |
| `piper mcp` | Serve coding agents, see [mcp.md](mcp.md) |
| `piper list` | List the stored comparisons (`--limit`, `--json`) |
| `piper show ID [FINDING]` | List the findings, or explain one. Filters: `--severity`, `--category`, `--search`, `--fixable`. `--regions` and `--suppressed` print the raw differences |
| `piper fix ID [FINDING]` | Print the proposed CSS; `--verified` keeps only fixes that were measured and helped |
| `piper screenshot ID [FINDING\|REGION]` | Write part of a screenshot as PNG (`--side`, `--full`, `--rect`) |
| `piper export ID` | Write a stored comparison to a file (`--format html`, `json`, `markdown` or `text`, `--output`, `--force` to replace) |
| `piper verify ID [FINDING]` | Try the fixes, or your own CSS, in a browser and measure them |
| `piper remediate REFERENCE TARGET` | Build one CSS patch, measured on several pages |
| `piper doctor` | Check Chromium and the data directory |
| `piper version` | Print the version |
| `piper help agents` | How a coding agent can use the command line alone |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done, and within the limits |
| 1 | `compare` found differences over the limits, `verify` measured no improvement, or `remediate` found no reliable fix |
| 2 | Wrong arguments |
| 3 | The command failed |
| 130 | Interrupted |

## Environment

| Variable | Meaning |
| --- | --- |
| `PIPER_DATA` | Directory of the history. Default: `piper` in the user's configuration directory. `--data` wins |
| `PIPER_CHROME` | Path of the browser. `--chrome` wins |
| `PIPER_TOKEN` | Token for `serve` and `mcp --http`, at least 16 characters. `--token-file` wins |

## `compare`

The reference is the page that looks right, the target is the one to correct. The report goes to standard output and progress to standard error.

**Output**

| Flag | Default | Meaning |
| --- | --- | --- |
| `--format` | `text` | `text`, `json`, `html` or `markdown`. Several, separated by commas, with `--output` |
| `--output` | | Directory for `report.*` and the PNG files. The default formats become `json,html`. With several viewports there is one subdirectory for each |
| `--json` | | A short summary as JSON, for scripts and agents. `--format json` is the full report |
| `--quiet` | | No progress, and no text report with `--output` |
| `--no-save` | | Do not add the comparison to the history |
| `--data` | | Data directory |

With `--format json` and several viewports the output is an array of reports.

**Limits for exit code 1**

| Flag | Default | Meaning |
| --- | --- | --- |
| `--fail-on` | `any` | `any` difference, a finding of severity `high`, `medium`, `low` or `info` or above, or `none` |
| `--max-diff` | | Percentage of changed pixels. Used alone, it replaces `--fail-on any`; with `--fail-on`, either one is enough |

**Page**

| Flag | Default | Meaning |
| --- | --- | --- |
| `--viewport` | `desktop` | `desktop` (1440x900), `mobile` (390x844 at 2x), `WxH` or `WxH@DPR`. Several with commas |
| `--color-scheme` | `light` | `light` or `dark` |
| `--locale`, `--user-agent` | | What the browser declares |
| `--wait-until` | `networkidle` | `load` or `networkidle` |
| `--wait-selector` | | Wait for an element |
| `--wait` | `300ms` | Extra time before the capture |
| `--nav-timeout`, `--timeout` | `45s`, `5m` | For each page, and for the whole comparison |

**What is compared**

| Flag | Default | Meaning |
| --- | --- | --- |
| `--threshold` | `0.1` | Colour distance from 0 to 1 under which pixels are equal |
| `--min-region` | `4` | Changed pixels under which an area is noise |
| `--ignore` | | Selector whose area is not compared. Can be repeated |
| `--ignore-region` | | `x,y,w,h` in CSS pixels of the reference. Can be repeated |
| `--hide` | | Selector to hide before the capture, such as a cookie banner. Can be repeated |
| `--check-stability` | | Load each page twice and leave out what the server changes between visits |
| `--verify` | | Also try the proposed fixes. Slower; without it no cause is `confirmed` |
| `--verify-budget` | `1m` | Time after which no other fix is tried |

**Pages behind a login**

| Flag | Meaning |
| --- | --- |
| `--header`, `--cookie` | `"Name: value"` and `name=value` for both pages |
| `--reference-header`, `--reference-cookie` | For the reference only |
| `--target-header`, `--target-cookie` | For the target only |
| `--headers-file` | Read them from a file, which keeps them out of the shell history |

One header on each line. `reference` or `target` before it limits it to one page; lines starting with `#` are ignored:

```
Accept-Language: en
target Authorization: Bearer ...
target Cookie: session=...
```

**Browser**, also for `serve`, `mcp` and `verify`

| Flag | Default | Meaning |
| --- | --- | --- |
| `--allow-internal` | | Internal `host` or `host:port` that the pages may use. Without it, addresses that are not public are refused |
| `--chrome` | | Path of the browser |
| `--concurrency` | `2` | Browsers at the same time, up to 16 |
| `--no-sandbox` | | Turns off the Chromium sandbox. Read [security.md](security.md) first |

## `serve`

| Flag | Default | Meaning |
| --- | --- | --- |
| `--addr` | `127.0.0.1:7373` | Any address that is not loopback needs a token |
| `--token-file` | | File with the token |
| `--queue` | `32` | Comparisons that can wait or run |
| `--max-age` | keep | Delete comparisons older than this, such as `720h` |
| `--max-size` | `5000` | Delete the oldest comparisons over this total, in MB |
| `--max-artifact-size` | `100` | Do not keep screenshots larger than this, in MB |

The last three also apply to `mcp`. The other commands never delete anything. The API is described in [architecture.md](architecture.md#http-api).

## `verify`

```bash
piper verify ID                    # the proposed fixes, within --limit and --verify-budget
piper verify ID f1                 # one of them
piper verify ID f1 --css fix.css   # your own CSS
echo '.title { color: #111 }' | piper verify ID f1 --css -
```

It opens the target again, so pages behind a login need `--target-header`, `--target-cookie` or `--headers-file`. Exit code 0 means `resolved` or `improved`, 1 that it did not help, 3 that it could not be measured.

## `remediate`

```bash
piper remediate https://reference.example https://target.example \
  --page /about --validate-page /contact --viewport desktop,mobile --output out
```

It tries the fixes one at a time and keeps one only when the result gets closer to the reference and no page gets worse. `--page` adds a path of both sites; `--validate-page` adds one that suggests no fix but where a fix must do no harm. At most 16 pages, counting each viewport, and `--max-iterations` fixes (40).

`--concurrency` pages are measured at the same time (4, at most 8), and half as many loaded, so lower it for a small server. It does not change which fixes are tried, nor in which order. `--timings` writes on stderr where the time went; what runs at the same time is counted for each page, so the sum is more than the duration.

`--output` receives `patch.css` (only when there is a patch), `remediation.json` and `remediation.md`. The site is never changed. The design is in [architecture.md](architecture.md#iterative-remediation).
