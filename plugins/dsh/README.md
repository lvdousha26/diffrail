# 在 DeepSeek Harness 里打开 Diffrail

[English](README.en.md)

在 DSH Web 的工作区文件栏点一下，就能用本机默认浏览器查看当前 Git 工作区的改动。默认只读，菜单里可以另开可编辑窗口。无需模型、API Key 或前端构建。

## Windows 安装

使用本机的 DSH Web 和 Git。已验证 DSH `0.4.0-rc.2`。解压 Diffrail Windows 压缩包并保留整个 `plugins\dsh` 文件夹。在解压后的根目录运行以下 PowerShell 命令。

```powershell
$plugin = (Resolve-Path -LiteralPath '.\plugins\dsh').Path
dsh plugin --profile web add $plugin
dsh --profile web
```

也可以在 DSH 的插件管理页选择添加第三方插件，输入上述目录的绝对路径。安装本地目录会建立链接，移动目录后需要重新安装。压缩包中的 `plugins\dsh\bin\diffrail.exe` 随插件使用，无需改 PATH。

## 使用

1. 打开一个本地 Git 工作区会话，在右侧栏选择「工作区文件」。也可按 Ctrl + Alt + P。
2. 点击文件栏右侧带减号和加号的 Diffrail 图标。关闭浏览器标签后，再点一次即可重新打开。
3. 在旁边的下拉菜单里选择「打开可编辑的 Diffrail」时，插件会另启可编辑会话。停止前请先保存修改。选择「停止本会话的 Diffrail」会关闭该会话的两个查看器。

每个 DSH 会话按只读和可编辑两种模式分别复用进程。会话销毁、插件停用或 DSH 退出时，托管进程随之关闭。关闭浏览器标签本身会保留进程。卸载插件可运行 `dsh plugin --profile web remove dsh-plugin-diffrail`。

## 本机边界

只支持所有者从本机回环地址直接访问 DSH Web。宿主依照会话标识读取 DSH 的当前工作目录，拒绝远程执行端、带代理转发标头的请求、UNC 路径及浏览器指定的任意文件路径。启动接口只返回状态，不返回 Diffrail 的地址或令牌。插件不调用模型，也不传递 DSH 或模型凭据。

Windows 上，从 DSH 打开的查看器与独立版共用 Diffrail 设置。若已开启**打开时自动总结**，即使只读打开，缓存未命中时也可能向所配模型发送文件名与抽样片段并产生费用。查看敏感项目之前，请先在 Diffrail 设置中关闭此项。

## 从源码运行

请在可信目录构建支持 `--managed` 的 Diffrail 0.4.0 或更新版本。用启动 DSH 的同一终端显式指定其绝对路径，例如 `$env:DIFFRAIL_BIN = 'C:\Tools\diffrail.exe'`。该值优先于随包程序。只使用可信的本地可执行文件，不要指向未经审核的工作区产物。

`client.js` 是直接交付的浏览器入口，使用 DSH 自带的 React 和界面组件。改动后重新加载插件即可，无需前端安装或编译。仓库根目录运行 `node --test "plugins/dsh/test/*.test.js"` 可执行本地测试。参阅官方的[插件安装说明](https://github.com/deepseek-ai/deepseek-harness/blob/dsh-v0.4.0-rc.2/docs/user/develop/basic/publish.md)和 [Web 插件模板](https://github.com/deepseek-ai/deepseek-harness/tree/dsh-v0.4.0-rc.2/packages/preset/agent-preset/skills/dsh-doc/templates/decoration)。
