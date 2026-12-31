# Open Diffrail from DeepSeek Harness

[中文](README.md)

Review the current Git worktree from the Files header in DSH Web. Diffrail opens read-only in your default browser. A separate menu action enables editing. No model, API key or frontend build is required.

## Windows setup

Use a local DSH Web installation and Git. Tested with DSH `0.4.0-rc.2`. Extract the Windows release and keep the whole `plugins\dsh` folder. In PowerShell, run these commands from the extracted release directory.

```powershell
$plugin = (Resolve-Path -LiteralPath '.\plugins\dsh').Path
dsh plugin --profile web add $plugin
dsh --profile web
```

You can also use **Plugins → Add plugin → Install a third-party plugin** and enter the absolute folder path. DSH links local folders. Reinstall the plugin if you move it. The release includes `plugins\dsh\bin\diffrail.exe` and needs no PATH changes.

## Review a session

1. Select a local Git workspace session. Open **Workspace files** in the right sidebar or press Ctrl + Alt + P.
2. Click the minus/plus icon at the right of the Files header. Click again to reopen a closed browser tab.
3. Choose **Open Diffrail with editing** from the adjacent menu for a separate editable viewer. Save your changes before choosing **Stop Diffrail for this session**, which closes both viewers.

Each DSH session reuses a process for each mode. Closing a browser tab leaves the process available. Disposing the session, disabling the plugin or exiting DSH shuts down its managed viewers. To uninstall, run `dsh plugin --profile web remove dsh-plugin-diffrail`.

## Local access

Use DSH Web as the owner directly on loopback. The host reads the working directory from the live DSH session. It rejects remote execution hosts, forwarded requests, UNC paths and browser-supplied file paths. The launch endpoint returns a status code only. Diffrail keeps its own URL and token. The plugin makes no model calls and does not pass DSH or provider credentials to the viewer.

On Windows, the viewer launched from DSH shares settings with standalone Diffrail. With **Summarize on open** enabled, a cache miss may send filenames and samples to your configured model and incur charges, even in read-only mode. Turn this option off in Diffrail before opening sensitive projects.

## Source checkouts

Build Diffrail 0.4.0 or later with `--managed` support in a trusted directory. Set an explicit absolute path in the same terminal that starts DSH, for example `$env:DIFFRAIL_BIN = 'C:\Tools\diffrail.exe'`. This overrides the bundled binary. Use a trusted local executable and avoid unreviewed workspace artifacts.

`client.js` is the shipped browser entry. It uses DSH's React and interface components directly. Reload the plugin after edits. No dependency installation or compilation is needed. Run `node --test "plugins/dsh/test/*.test.js"` from the repository root. See the official [plugin installation guide](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.4.0-rc.2/docs/user/develop/basic/publish.md) and [Web plugin template](https://github.com/deepseek-ai/deepseek-harness/tree/dsh-v0.4.0-rc.2/packages/preset/agent-preset/skills/dsh-doc/templates/decoration).
