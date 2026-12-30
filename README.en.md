# Diffrail

[简体中文](README.md) · [Download for Windows x64](https://github.com/lvdousha26/diffrail/releases/latest/download/diffrail.exe) · [Releases and checksums](https://github.com/lvdousha26/diffrail/releases/latest)

Keep a Git diff open while a coding agent works. Press `V` when you finish reviewing a file. If the agent edits it again, the file returns to the unread list and the rest of your progress stays put.

![Diffrail with a file filter, two aligned versions of a TypeScript file and word-level highlighting](docs/review.png)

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

## Review a change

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
- Preview is limited to 4 MiB and 100,000 patch lines per file. Oversized untracked files have no line counts. Patches over 1,200 display rows render a moving window around the viewport. Large patches and exceptionally long lines use horizontal scrolling.
- Open trusted checkouts only. The server binds to `127.0.0.1` with a fresh access token per launch. Keep the full URL private. Assets are bundled. Diffrail sends no code to a remote service and makes no model calls. Git may still run configured filters.

## Build and test

Go 1.25.1 or later and Git are required. The browser UI is embedded directly in the binary.

```sh
go build -trimpath -buildvcs=false -ldflags="-s -w" -o diffrail .
go test ./...
go vet ./...
```

Use `diffrail.exe` as the output name on Windows. Parser tests require Node.js. The optional browser test also requires Playwright and Chromium.

```sh
node --test tests/diff.test.mjs
node tests/browser.cjs ./diffrail
```

[MIT license](LICENSE)
