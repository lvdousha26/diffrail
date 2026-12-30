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

Open **AI summary** and enter an OpenAI-compatible Chat Completions base URL, model name and your API key. The model must support JSON mode. Enter a base such as `https://api.openai.com/v1` or a full endpoint ending in `/chat/completions`. Remote providers require HTTPS and a key. Loopback services can use HTTP and an empty key.

Choose **Current file** or **All changes** and click **Generate summary**. All changes covers the selected Git comparison, including entries hidden by file or review filters. One request produces 2–4 topics, or one for a single candidate. Each title names the change and the next sentence explains its effect. Hover to find related files, click a title to split it into up to four subtopics, or choose **Source** to inspect the local changes.

| Mode | When requests run |
| --- | --- |
| On demand, the default | Load a new topic when you open it. Revisiting a topic reuses its result |
| Prefetch one level | Prepare expandable children sequentially, up to four extra requests. Deeper prefetching waits until you open a child |

The footer counts requests and reported tokens for this tab. Hover over it for input and output totals. **Stop** interrupts the active request and drops pending work. The provider may still charge for requests already sent. Changes to the reviewed scope invalidate the summary without starting another request.

**Sampling and privacy**. Each request receives up to 12 locally prepared candidates. Broad changes use representative files from path ranges. Large files use excerpts from changed lines and hunks. Topics marked **Sampled** can miss details. Diffrail checks the grouping and source references. Verify model explanations against the code.

After you click Generate, the configured provider can receive filenames, added and deleted lines, some hunk headings and change counts from the selected scope. Diffrail skips known binary and common credential files and masks some credential formats. These filters can miss secrets. Check the content and use a trusted service. Diffrail keeps the key in memory and sends it to your provider for authentication. Clear it in AI settings, exit the process, or let the session expire after 30 idle minutes.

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
node --test tests/diff.test.mjs tests/summary-tree.test.mjs
node tests/browser.cjs ./diffrail
node tests/summary.cjs ./diffrail
```

[MIT license](LICENSE)
