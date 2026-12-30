# Diffrail

[简体中文](README.md) · [Download for Windows x64](https://github.com/lvdousha26/diffrail/releases/latest/download/diffrail.exe) · [Releases and checksums](https://github.com/lvdousha26/diffrail/releases/latest)

Keep a Git diff open while a coding agent works. For a large change, start with a few topics. See what changed and who it affects, then open the exact lines to check the explanation.

![Diffrail showing a split diff and four topics with concise explanations of their effects](docs/summary.png)

This example uses a synthetic repository and a mock provider. Reviewing, editing and paging through large files work without a model or API key.

## Run it

You need Git on your path and a modern browser. On Windows, drag a repository folder onto `diffrail.exe` or give it a path in PowerShell.

```powershell
.\diffrail.exe "D:\code\my-project"
```

With Diffrail on your `PATH`, run `diffrail` anywhere inside a checkout. It opens your default browser. Keep the terminal open and press `Ctrl+C` to stop the server. If the browser doesn't open, copy the complete URL from the terminal, including the fragment after `#`.

| Option | Behavior |
| --- | --- |
| `--read-only` | Disable the editor on the server |
| `--no-open` | Print the local URL without opening a browser |
| `--port 7820` | Choose a loopback port instead of using an available one |
| `--version` | Print the version and exit |

Place options before the directory. The portable build needs no Go installation, Node.js runtime or browser extension.

## Explore a large diff

Click the list icon (**Review by topic**) and enter an OpenAI-compatible Chat Completions base URL, model name and your API key. The model must support JSON mode. Enter a base such as `https://api.openai.com/v1` or a full endpoint ending in `/chat/completions`. Remote providers require HTTPS and a key. Loopback services can use HTTP and an empty key.

Choose **Current file** or **All changes**. The latter includes files hidden by filters. Expect two to four topics, or one for a single block. Each title names the change and the next sentence explains its effect.

Hover over a changed line to highlight the corresponding topic. Pause over a topic to bring its code into view, preferring the current file. Click a title to drill down up to four levels. The breadcrumb takes you back to any ancestor. Hovering, going back and opening **Source** use local data only.

| Mode | When requests run |
| --- | --- |
| Quick sample · On demand (default) | **Generate summary** makes an initial request. Opening a new branch may make another. Each request uses up to 12 candidates and may miss changes |
| Quick sample · Prefetch one level | Prepare expandable children sequentially, up to four extra requests. Deeper prefetching waits until you open a child |
| Every block | **Estimate usage** scans locally. Set an optional budget and click **Summarize every block**. Batches return one short summary per block. Only those summaries go into subsequent merges. Page through the remaining blocks at level four |

**Coverage and cost**. Every block follows Git hunks, splitting large hunks about every 8 KiB. Before each batch, Diffrail checks reported usage plus the estimate for the next request against the budget. It estimates missing usage too. Actual charges can vary. The footer shows usage for this tab. **Stop** lets you resume in the same session. In-flight requests may still be billed. Coverage counts validated or reused blocks. Always verify model interpretations against the source. A run supports up to 32,768 blocks and 32 MiB of compressed pending input. Choose a narrower scope if you reach either limit.

**Updating a review**. Editing pauses review. After a save or external write, topics tied to changed files are marked out of date. Other branches remain available. Click **Update changes** to refresh. Every block reuses unchanged blocks and intact subtrees. Quick sample reuses groups for identical model inputs. Optional **Auto-update** sends fresh changes after about three quiet seconds with the panel visible. It can incur additional charges. Closing the panel disables it. The comparison follows HEAD. When a branch advances, a notice lists previously changed paths affected by the net commit diff. A history lookup timeout skips the notice.

**Privacy**. Generating a review can send filenames, added and deleted lines, hunk headings and counts to your chosen provider. Every block sends all eligible changes. Diffrail skips known binary and common credential files and masks some credential formats. Filters can miss secrets. Check the content and use a trusted service. The key and cache live in session memory. The key goes only to your provider. Clearing the key, reloading the page, quitting or 30 idle minutes ends the session. Changing the interface language reloads the page and changes the language of new summaries.

## Review a change

![Diffrail with a file filter, two aligned versions of a TypeScript file and word-level highlighting](docs/review.png)

**All changes** compares HEAD with the working tree and includes new, non-ignored files. An edit that you stage and then undo in the working tree cancels out in this view. **Staged** shows what will go into a commit. **Unstaged** compares the working tree to the index. Repositories without a first commit work too.

- Use `/` to filter by file or directory and Enter to open the first match. Drag the divider to resize the file rail.
- Move between files with `J` / `K` and between hunks with `N` / `P`. Toggle split and unified layouts with `D`, and wrapping with `W`. Settings control context lines, language and theme.
- Click a new line number to copy a reference such as `src/http/retry.ts:36` for your agent.
- Press `V` to toggle a file's reviewed state, `U` to jump to the next unread file, or filter out reviewed files. Progress is scoped to the comparison and survives reloads in the same tab.
- Press `E` to edit plain text near the current change. Save with `Ctrl+S` or `⌘S` and cancel with `Esc`. Only working files can be edited. The staged view stays read-only. Diffrail never stages, commits or discards changes.
- Use `R` for a full rescan, `B` to toggle the file rail and `?` for the shortcut list.

## Updates and limits

A visible tab checks Git status and file metadata about every two seconds. Click **Live** to pause. A writer that preserves timestamps, sizes and modes can escape the quick check. Press `R` to rescan.

Saving checks the on-disk contents, writes a temporary file in the same directory, then checks again before replacing the original. If another writer changed the file, you can copy the draft or reload. An external write can still race the final check and replacement. Pause continuous writers before saving. Replacement preserves ordinary permission bits but may change hard links, ACLs or extended attributes.

- The editor accepts regular UTF-8 files up to 2 MiB and preserves the original BOM and LF or CRLF convention. Mixed endings, links and binary files are excluded.
- Patches over 1,200 display rows render a moving window around the viewport. Above 4 MiB or 100,000 patch lines per file, choose **Browse changed lines** to page through additions and deletions locally. Jump to a page or go straight to the end. Each page has up to 64 records, with very long lines split into fragments. The file list omits counts for oversized untracked files. Very large changes may still hit Git timeouts.
- Open trusted checkouts only. The server binds to `127.0.0.1` with a fresh access token per launch. Keep the full URL private. Assets are bundled and model calls are off by default. Git may still run configured filters.

## Build and test

Go 1.25.1 or later and Git are required. The browser UI is embedded directly in the binary.

```sh
go build -trimpath -buildvcs=false -ldflags="-s -w" -o diffrail .
go test ./...
go vet ./...
```

Use `diffrail.exe` as the output name on Windows. Frontend tests require Node.js. The browser tests also require Playwright and Chromium. Summary tests use temporary Git repositories and a local mock provider with no real credentials.

```sh
node --test tests/diff.test.mjs tests/summary-tree.test.mjs tests/hover.test.mjs
node --test tests/browser.cjs tests/summary.cjs tests/full.cjs tests/hover.cjs tests/commits.cjs tests/depth.cjs tests/consent.cjs
```

[MIT license](LICENSE)
