# Diffrail

[简体中文](README.md) · [Windows x64 executable](https://github.com/lvdousha26/diffrail/releases/latest/download/diffrail.exe) · [Portable ZIP with DSH plugin](https://github.com/lvdousha26/diffrail/releases/latest/download/diffrail-windows-amd64.zip) · [Releases and checksums](https://github.com/lvdousha26/diffrail/releases/latest)

**A semantic review tool for AI-generated code.**

Git diffs show changes by file and line. Turn on **Review by topic** to group related edits across files by feature and see how behavior changes and who might be affected. Follow a coding agent's work in a desktop window or your browser, review a public pull request or explore a project, document or paper.

![A follow-up about retrying non-GET requests links to the relevant line in the split diff](docs/summary.png)

This example uses a synthetic repository and a mock provider. Reviewing, editing and paging through large files work without a model or API key.

## With 8,000 lines changed, where do you start?

AI can write code faster than people can make sense of it.

Suppose a coding agent changes 8,000 lines across 80 files. Ask what changed and you might get an answer like this.

> I refactored authentication, added a request cache and optimized database queries.

That gives you the broad strokes. Which lines deserve a closer look? In Diffrail, you might open **Authentication**, skim the changes to token expiry and failed logins, then follow **Permission checks** to this one-line change.

```diff
- if user.is_admin:
+ if user.is_authenticated:
```

Can any signed-in user now perform an action that used to require admin privileges? Ask that question in the topic, check the relevant implementation and tests, then return to the overview to review the cache and database changes.

Even if a model can read an entire repository at once, your time and attention are still limited. **You decide what to skim and what to check line by line.**

## Run it

On Windows, double-click `diffrail.exe` or drag a project folder, patch or document onto it. Diffrail opens a desktop window using the WebView2 Runtime on your computer. Closing that window also stops its local server.

Live worktree review requires Git on your `PATH`. Pass a path in PowerShell or add Diffrail to your `PATH` and run `diffrail` anywhere inside a checkout.

```powershell
.\diffrail.exe "D:\code\my-project"
```

If WebView2 is unavailable, Diffrail opens your default browser. Linux and macOS also use the browser. In **browser mode**, keep the terminal open and press `Ctrl+C` to stop the server. If you open the page manually, copy the complete URL from the terminal, including the fragment after `#`.

| Option | Behavior |
| --- | --- |
| `--read-only` | Disable the editor on the server |
| `--project` | Read the directory as a project, ignoring its Git history |
| `--browser` | Open the default browser directly |
| `--no-open` | Print the local URL and let you choose a browser. Cannot be combined with `--browser` |
| `--port 7820` | Choose a loopback port instead of using an available one |
| `--version` | Print the version and exit |
| `--licenses` | Print the third-party licenses embedded in the executable |

Place options before paths. The standalone viewer needs no Go installation, Node.js runtime or browser extension.

## Open other sources

Click the folder icon at the top left to choose a file or folder, or paste a public GitHub PR link. Starting outside a worktree without arguments opens the same chooser. Select **Compare two versions**, then choose the earlier and later versions in order. Imports are read-only. Use the back arrow to return to the original workspace.

At desktop widths, the topic panel opens alongside the text or diff when a source has readable content. With **Summarize on open** enabled, narrow windows show it too. Use **Review by topic** to show or hide the panel. Loading cached topics and browsing text make no model requests.

| Source | Command | What you see |
| --- | --- | --- |
| Public pull request | `diffrail https://github.com/octocat/Hello-World/pull/6` | An anonymous GitHub diff with file and line counts checked against PR metadata |
| Local patch | `diffrail changes.patch` | A unified diff or a single-commit `git format-patch` saved as `.diff` or `.patch`. No patch is applied |
| Project without history | `diffrail --project .` | Current modules, responsibilities and dependencies |
| Two folders | `diffrail old new` | Differences between files paired by relative path |
| Document or paper | `diffrail paper.pdf` | Topics linked to the text, with claims, evidence and limitations distinguished |
| Two versions | `diffrail draft.docx final.docx` | Text differences and their effect on wording, claims or evidence |

![Hovering over a topic highlights the corresponding results in a sample paper](docs/reading.png)

This example uses a fictional paper and a mock model. Single documents keep extracted line numbers. The file rail starts collapsed. Press `B` to show it.

- Read UTF-8 text, source files, Markdown, LaTeX source, DOCX body text and PDFs with a text layer. PDF extraction requires Poppler's `pdftotext` on your path. Check with `pdftotext -v`. Page breaks are retained. Columns, formulas and images may lose detail. Scanned pages need separate OCR.
- Public PRs are subject to GitHub's anonymous rate limit. Diffrail rejects diffs over 16 MiB and inconsistent totals. For private or oversized PRs, export a complete local unified patch within the import limits.
- Folder imports filter common credential stores, dependencies, build directories and binary files. Other files ignored by `.gitignore` may appear. Check the file list and skipped count. An unreadable version excludes both sides of that pair.
- Each input and the generated diff are capped at 32 MiB apiece, with at most 10,000 distinct file paths. Each text file and the generated diff are limited to about 500,000 lines. Imports opened through the folder icon stay in local memory. Up to four active imports share a process and expire after two idle hours. Reopen a source to read a new version.

## Trace a paper's claims to the experiments

When you open a single document, Diffrail checks for an abstract, methods, results and citations. It automatically organizes English and Chinese research papers by claim, linking each claim to methods, evidence and limitations. Other documents follow their own structure. Detection runs locally without a model request. Summary generation follows your startup preference.

For a claim like “A smaller model speeds up inference,” expand **Evidence & sources** to check the method, measurements and limitations. Was the speedup measured on a single device or at a specific batch size? Several claims can cite the same table. Click a note for the extracted text or a page number for the original PDF.

- **Cost**. Quick sampling can miss evidence or point to a broad excerpt. Smart overview estimates locally and reads the eligible text together when it fits. Full review summarizes every eligible block and combines short summaries and references across batches. The tree has at most four levels. Paper and ordinary reading caches are separate.
- **Sources**. The model suggests connections. Diffrail maps input IDs to sections and lines and also matches figure numbers, captions and LaTeX references locally. A missing link means no source was identified in this review. Verify both model citations and local matches against the original.
- **Original PDF**. Put `pdftotext` and either `pdftocairo` or `pdftoppm` on PATH. Open **PDF** in the toolbar to browse or zoom without a key. Diffrail renders pages on demand and highlights text with a unique match. Otherwise it opens the physical page. Scanned papers need separate OCR.
- **Read figure**. In a PDF paper session, open the page and choose **Read figure**. Adjust the crop and check the preview and context. Optionally enter a vision model on the same endpoint. A blank model field uses the current model. Only **Send this crop** sends the selected image and context. Check sensitive pixels yourself. The model must accept images. Figure usage is shown separately and excluded from the text budget. Matching crops and contexts reuse answers. Optional persistent caching stores only the interpretation and fingerprints for each crop.

## DeepSeek Harness plugin

Extract the [Windows ZIP](https://github.com/lvdousha26/diffrail/releases/latest/download/diffrail-windows-amd64.zip) and run these commands in its root directory.

```powershell
$plugin = (Resolve-Path -LiteralPath '.\plugins\dsh').Path
dsh plugin --profile web add $plugin
dsh --profile web
```

In a local DSH Web session, click the Diffrail icon in the Files sidebar. The plugin opens a read-only view in your default browser. Use the menu to open an editable view or stop the viewer. Closing the tab leaves the process available for reuse in that session. The plugin never passes DSH model credentials to Diffrail. Tested with DSH `0.4.0-rc.2`. See [installation, usage and removal](plugins/dsh/README.en.md).

## Explore a large diff

In the topic panel, enter an OpenAI-compatible Chat Completions base URL, model name and your API key. The model must support JSON mode. Enter a base such as `https://api.openai.com/v1` or a full endpoint ending in `/chat/completions`. Remote providers require HTTPS and a key. Loopback services can use HTTP and an empty key.

**Summarize on open (Windows)** is checked on first setup. Click **Save locally & enable auto summaries** to apply it the next time you open any source. A cache hit immediately shows topics and subtopics. Click a subtopic to jump to its source. On a miss, a local outline shows files, functions or sections while Diffrail sends filenames and samples to the configured model in at most one request. Charges may apply. Topics are cached locally as plain text. Retry failed requests manually.

Turn it off in the welcome screen settings or **AI settings** before opening sensitive content. It stays off until you enable it. Changing the endpoint, model or key requires a new choice. Continuous updates, full reviews, figure reading and Q&A have separate controls.

**Remember model settings on Windows**　After you save settings, the next time you open **Review by topic**, Diffrail restores the URL and model and shows **Saved** in the empty key field. You can switch models at the same endpoint. Changing the endpoint requires entering a new key. To use new settings once, generate without saving. Saving and restoring settings make no model requests.

The standalone viewer and viewers launched by DSH share one profile per Windows account. Diffrail encrypts the profile with [Windows DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) in `%LOCALAPPDATA%\Diffrail\model.dpapi`. Other programs running as the same user may be able to decrypt it. Use temporary settings on shared accounts. **Delete saved settings** removes the profile and keeps cached topics. Other operating systems use temporary settings only.

Choose **Current file** or **All changes**. The latter includes files hidden by filters. Expect two to four topics, or one for a single block. At every level, summaries lead with the problem and explain who is affected and when. For example, “Prevent duplicate orders on timeout” could explain that retries keep the same request ID so the server can recognize a repeat order. When the goal is unclear, summaries stick to observable behavior.

Hover over a changed line or turn the wheel in the topic panel to switch topics. Only the current topic shows its summary and subtopics. It stays open when the pointer leaves. Click a filename or subtopic to jump to the source. Click a title to drill down up to four levels. Use the breadcrumb to go back.

**Explain selection** — Drag across text in code, a document, a topic card or a paper citation. Selecting and copying stay local. Click the small icon beside the selection or press `Alt+E` to request an explanation, even before generating a summary. Press `Esc` to dismiss or stop. Select up to 256 characters within one line or card field. Diffrail checks for sensitive content locally and sends the selection plus up to 768 characters of context to the configured model. Inspect the text first as masking can miss secrets.

Explanations allow up to 256 output tokens. The pop-up shows usage separately from the summary budget. A canceled request may still incur charges. The page keeps up to 32 successful explanations in memory for repeat selections with the same context and settings. Reloading or closing the page clears them.

**Related changes.** Diffrail looks for function definitions and calls, imports, routes, tests and shared identifiers locally. Grouping requests use short links between block IDs when available. Larger merges try to put related changes in the same batch. Quick sample uses only the sampled evidence. Dynamic calls and ambiguous names can be missed. A fully cached tree keeps its existing groups.

**Check.** Expand the list above the topics to inspect changes to permissions, authentication and input checks, destructive database operations or disabled security checks. Each entry links to its source. Quick sample checks even unsampled changes locally. Smart overview and Every block show results at the estimate stage. These rules operate within individual blocks, skip common documentation, test and fixture paths, and list up to 32,768 matches. Check the code for missed cases and false positives, especially across blocks. Grouping hints and local checks add no model calls.

**Ask about a topic.** Click the question bubble next to the file links. Enter sends up to 500 characters and Shift+Enter inserts a line break. Each request includes the question, the topic title and impact, at most one previous exchange for that topic, and up to four masked excerpts. Diffrail checks up to eight files, prioritizing filenames and keywords. Excerpts and labels together fit in 4 KiB. For broad topics, name the file or open a subtopic first. Click a citation to jump to the source.

Only sending a question calls the model, with up to 512 output tokens. The meter below the input tracks Q&A separately. The overview and tree budgets do not cover questions. You can stop an in-flight request, which may still be billed. Repeated questions in the same topic reuse answers from the most recent 64 successful exchanges in memory. Rebuilding the tree or ending the session clears these exchanges. They stay out of the disk cache.

**Follow a topic across files.** Click the filename below a title to jump to its lines. For topics spanning several files, click the file count to see up to nine paths per page. Switching topics closes the previous list. Click `</>` to see the original lines together. On narrow screens, a filename opens its source directly. Moving between files, going back and viewing source use local data only.

| Mode | When requests run |
| --- | --- |
| Quick sample · Two levels (default) | One request generates both levels. A single candidate gets one summary. Drilling into a topic can prefetch the next level with up to four extra requests. Each request uses up to 12 candidates and may miss changes |
| Quick sample · On demand | **Generate summary** makes an initial request. Opening a new branch may make another. Switching to this mode stops background prefetching |
| Smart overview | **Estimate usage** checks locally whether everything fits in one request. Confirm to generate an overview and expand topics on demand. Larger inputs use the Every block workflow |
| Every block | **Estimate usage** scans locally. Set an optional budget and click **Summarize every block**. Once the tree is ready, you can open any topic without another model request. Page through the remaining blocks at level four |

**Smart overview** lets you set the **Context window** to match your provider's model. Choose 8K, 16K, 32K, 64K (default) or 128K. Diffrail estimates the prompt, file labels and content and reserves space for the reply. A single overview accepts up to 256 blocks and a 256 KiB encoded user message. The model's actual limits may differ from the estimate.

When the estimate says **Single-request overview**, click **Generate overview**. The first request includes all eligible additions and deletions in scope, omitting unchanged context lines. For a single document or project it includes the readable text. The number of blocks **included** tells you what went into grouping. The overview may still miss important details. Expanding an uncached topic sends only that branch's content, up to four levels deep. **The budget covers the initial overview only. Expanding topics may cost extra.**

**Building a tree.** In supported languages, Diffrail groups nearby edits within a function or import block and splits larger changes at declarations or dense clusters of branches. Blocks are capped at about 8 KiB. In Every block, a first review of up to 12 blocks and 24 KiB of labels and excerpts takes one request. Up to four blocks appear directly. For 5–12 blocks, the response includes a summary for every block plus two to four parent topics. Larger inputs run in up to three concurrent batches at a time. Later merges use short summaries, including selected sentences from the original block summaries about behavior, exceptions or permissions. They require no further source text.

**Cost and retries.** Diffrail reserves estimated tokens for each batch and reduces concurrency or pauses if the budget runs low. Unreported usage counts at the estimated rate. Actual charges may differ. The footer shows usage for this view. **Stop** lets you resume in the same session. In-flight requests may still be billed. A run supports up to 32,768 blocks and 32 MiB of compressed pending input.

Diffrail fixes unambiguous JSON formatting issues locally, such as an integer ID written as `"6"`. If a batch fails, it keeps valid individual summaries with unique IDs. Click **Retry** to fill the gaps. If only the parent grouping failed, retrying uses just the short summaries. Check the covered, skipped and failed counts against the source. Models can still misread details.

When a smart overview is incomplete, the next attempt reuses unambiguous topic summaries in place of source text where possible. A reply that cannot be parsed requires retrying that request. A failed expansion retries only the selected branch. Diffrail stops before sending a block or merge that exceeds the chosen window.

**Updating a review.** Editing pauses review. After a save or external write, topics tied to changed files are marked out of date. Other branches remain available. Click **Update changes** to refresh. Smart overview can substitute short summaries for unchanged topics. Every block reuses unchanged blocks and intact subtrees. Quick sample reuses groups for identical model inputs.

Optional **Auto-update** sends fresh changes after about three quiet seconds with the panel visible. It can incur additional charges. If an overview grows too large for a single request, Diffrail pauses for you to confirm the batch estimate before sending more requests. Closing the panel disables auto-update. The comparison follows HEAD. When a branch advances, a notice lists previously changed paths affected by the net commit diff. A history lookup timeout skips the notice.

**Cache this review locally.** Automatic summaries use the disk cache. With temporary settings, summaries stay in memory by default. Check this option to save quick groups, smart overviews and their expanded branches, completed trees and content fingerprints in `diffrail-topics` under your user cache directory (`%LOCALAPPDATA%\diffrail-topics` on Windows). Entries have no fixed expiry. When a write exceeds 128 MiB or 2,048 entries, Diffrail removes the oldest entries by modification time. Existing summaries survive upgrades. Updated prompts apply to newly generated summaries.

If you saved model settings on Windows, the panel checks for a match on endpoint, model, source, comparison, language and content. Automatic startup looks for the first two levels of the whole source. With automatic generation off, the latest matching single-file review is eligible too. Click **Generate summary** if nothing matches. In a restored tree, click **Generate this topic** for a missing branch. Other branches continue to use only the local cache.

**Privacy.** Keys stay in memory by default and go only to the selected provider when you run a review. Reloading, changing language, quitting or 30 idle minutes ends the session. Ending a session or clearing the topic cache keeps any settings you explicitly saved. The topic cache excludes keys and raw inputs. Summaries are plain text and can contain sensitive details. **Clear disk cache** removes all Diffrail topics saved under your user account.

Generating a review can send filenames, text or diff excerpts, headings and counts to your chosen provider. Smart overview and Every block may send a whole paper or project. Diffrail skips known binary and common credential files and masks some credential formats. Filters can miss secrets. Check the content and use a trusted service.

## Review a change

![Diffrail with a file filter, two aligned versions of a TypeScript file and word-level highlighting](docs/review.png)

**All changes** compares HEAD with the working tree and includes new, non-ignored files. An edit that you stage and then undo in the working tree cancels out in this view. **Staged** shows what will go into a commit. **Unstaged** compares the working tree to the index. Repositories without a first commit work too.

- Use `/` to filter by file or directory and Enter to open the first match. Drag the divider to resize the file rail.
- Move between files with `J` / `K` and between hunks with `N` / `P`. Toggle split and unified layouts with `D`, and wrapping with `W`. Settings control context lines, language and theme.
- Click a new line number to copy a reference such as `src/http/retry.ts:36` for your agent.
- Press `V` to toggle a file's reviewed state, `U` to jump to the next unread file, or filter out reviewed files. Progress is scoped to the comparison and survives reloads in the same window or tab.
- Press `E` to edit plain text near the current change. Save with `Ctrl+S` or `⌘S` and cancel with `Esc`. Only working files can be edited. The staged view stays read-only. Diffrail never stages, commits or discards changes.
- Use `R` for a full rescan, `B` to toggle the file rail and `?` for the shortcut list.

## Updates and limits

A visible window or tab checks Git status and file metadata about every two seconds. Click **Live** to pause. A writer that preserves timestamps, sizes and modes can escape the quick check. Press `R` to rescan.

Saving checks the on-disk contents, writes a temporary file in the same directory, then checks again before replacing the original. If another writer changed the file, you can copy the draft or reload. An external write can still race the final check and replacement. Pause continuous writers before saving. Replacement preserves ordinary permission bits but may change hard links, ACLs or extended attributes.

- The editor accepts regular UTF-8 files up to 2 MiB and preserves the original BOM and LF or CRLF convention. Mixed endings, links and binary files are excluded.
- File lists over 300 rows (including folders) and patches over 1,200 display rows render only the area around the viewport. Above 4 MiB or 100,000 patch lines per file, choose **Browse changed lines** to page through additions and deletions locally. Jump to a page or go straight to the end. Each page has up to 64 records, with very long lines split into fragments. The file list omits counts for oversized untracked files. Very large changes may still hit Git timeouts.
- Open trusted checkouts only. The server binds to `127.0.0.1` with a fresh access token per launch. Keep the full URL private. All assets are bundled. With **Summarize on open** enabled, opening a source may send samples to the provider and incur charges. Git may still run configured filters.

## Build and test

Go 1.25.1 or later and Git are required. The UI is embedded directly in the binary. On Windows, use the GUI build so double-clicking opens the viewer without a console.

```powershell
go build -trimpath -buildvcs=false -ldflags="-s -w -H windowsgui" -o dist/diffrail.exe .
```

On Linux and macOS, use `go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/diffrail .` instead. After building, run the checks from the repository root.

```sh
go test ./...
go vet ./...
```

Frontend tests require Node.js. The browser tests also require Playwright and Chromium. Summary tests use temporary Git repositories and a local mock provider with no real credentials.

```sh
node --test tests/diff.test.mjs tests/summary-tree.test.mjs tests/hover.test.mjs
node --test tests/browser.cjs tests/summary.cjs tests/full.cjs tests/hover.cjs tests/commits.cjs tests/depth.cjs tests/consent.cjs
node --test tests/imports.cjs tests/reading-summary.cjs "plugins/dsh/test/*.test.js"
node --test tests/small-tree.cjs tests/navigation.cjs tests/cache.cjs tests/questions.cjs tests/risks.cjs tests/profile.cjs
node --test tests/rail.cjs tests/lazy.cjs tests/smart.cjs tests/paper.cjs tests/startup.cjs tests/explain.cjs
node --test tests/startup-outline.test.mjs tests/auto-start.cjs
```

[MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.txt)
