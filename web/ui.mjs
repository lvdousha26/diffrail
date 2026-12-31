export const $ = id => document.getElementById(id);
export function element(tag, cls, text) {
  const el = document.createElement(tag);
  if (cls) el.className = cls;
  if (text != null) el.textContent = text;
  return el;
}

const paths = {
  explain: 'M3 5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-8l-6 4v-4a2 2 0 0 1-2-2ZM9.5 8a2.5 2.5 0 1 1 4 2c-1 .6-1.5.9-1.5 1.7M12 14h.01',
  pull: 'M5 8v8m14 0V9a4 4 0 0 0-4-4h-3m3-3-3 3 3 3M8 5a3 3 0 1 1-6 0 3 3 0 1 1 6 0ZM8 19a3 3 0 1 1-6 0 3 3 0 1 1 6 0ZM22 19a3 3 0 1 1-6 0 3 3 0 1 1 6 0Z',
  outline: 'M4 5h3v3H4zM4 12h3v3H4zM11 6.5h9m-9 7h9M11 19h6',
  left: 'm15 6-6 6 6 6', first: 'M5 5v14m13-14-7 7 7 7', last: 'M19 5v14M6 5l7 7-7 7',
  repo: 'M4 18V5a3 3 0 0 1 3-3h13v20H7a3 3 0 0 1 0-6h13M8 6v6m0 7h8',
  branch: 'M6 3v12m0 0c0-6 12 0 12-9M9 18a3 3 0 1 1-6 0 3 3 0 1 1 6 0ZM21 5a3 3 0 1 1-6 0 3 3 0 1 1 6 0Z',
  refresh: 'M20 10A8.3 8.3 0 0 0 6 6L3 9m0-6v6h6m-5 5a8.3 8.3 0 0 0 14 4l3-3m0 6v-6h-6',
  unified: 'M3 3.5h18v17H3zM3 12h18',
  split: 'M3 3.5h18v17H3zM12 3.5v17',
  keys: 'M2 5h20v14H2zM6 9h.3m3.7 0h.3m3.7 0h.3m3.7 0h.3M6 12h.3m3.7 0h.3m3.7 0h.3m3.7 0h.3M8 15.5h8',
  settings: 'M3 7h9m5 0h4M3 17h4m5 0h9M17 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0M12 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0',
  up: 'm6 15 6-6 6 6', down: 'm6 9 6 6 6-6', right: 'm9 6 6 6-6 6', close: 'M6 6l12 12M6 18 18 6',
  search: 'M16.5 10a6.8 6.8 0 1 1-13.6 0 6.8 6.8 0 1 1 13.6 0Zm-1.8 4.7 6 6',
  filter: 'M3 5h18M6 12h12M9 19h6',
  'check-circle': 'M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 1 1 19 0ZM8 12l3 3 5-6',
  sidebar: 'M3 3.5h18v17H3zM9 3.5v17',
  copy: 'M9 9h12v12H9zM15 6V3H3v12h3',
  wrap: 'M3 5h18M3 11h14a3.5 3.5 0 0 1 0 7h-5m2.5-2.5L12 18l2.5 2.5M3 18h4',
  edit: 'M4 20l4.8-1L21 6.8 17.2 3 5 15.2zM14 6l3.8 3.8',
  save: 'M4 3h12l4 4v14H4zM8 3v6h8V3m0 18v-7H8v7',
  diff: 'M5 2h10l4 4v16H5zM14 2v5h5M9 11h6m-6 6h6m-3-3v6',
  folder: 'M2.5 5h7l2 2h10v12h-19z',
  file: 'M5 2h9l5 5v15H5zM14 2v6h5',
  code: 'm8 6-6 6 6 6m8-12 6 6-6 6m-3-14L10 20',
  ok: 'm5 12 4.5 4.5L19 7',
  lock: 'M5 10h14v11H5zM8 10V7a4 4 0 0 1 8 0v3M12 14v3',
  alert: 'M12 3 2 21h20zM12 10v4m0 3v.2',
  hash: 'M9 3 6 21M18 3l-3 18M4 9h17M3 15h17',
  eof: 'M20 12a8 8 0 1 1-16 0 8 8 0 1 1 16 0ZM6 18 18 6',
};

export function icon(name) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  const shape = document.createElementNS(ns, 'path');
  shape.setAttribute('d', paths[name]);
  svg.append(shape);
  return svg;
}

const zh = {
  'Summarize on open': '打开时自动总结',
  'For all sources, load two levels from the local cache. On a miss, send filenames and samples to the model. Charges may apply. Topics are cached in plain text.': '所有来源优先显示本机缓存的两层摘要。未命中时发送文件名和抽样片段给模型，可能计费。摘要以明文缓存在本机。',
  'automatic review disabled': '自动总结已关闭。可手动生成。',
  'Explain selection': '划词解释', 'invalid selection': '无法解释这段选区，请重新选择。',
  'sensitive selection': '选区或文件可能含敏感信息，未发送给模型。',
  'selection outside review': '选区不在当前审阅范围内。',
  'Open original PDF': '查看原版 PDF',
  'invalid topic question': '无法发送，请检查问题长度和敏感信息。',
  'question in progress': '上一条追问仍在处理，请稍后再试。',
  'unknown summary': '找不到这个主题，请重新生成。',
  'Cache this review locally': '缓存本次摘要', 'Clear disk cache': '清除磁盘缓存',
  'Saves summaries locally as plain text. They may contain sensitive details.': '开启后以明文保存摘要，可能包含敏感细节。',
  'topic cache unavailable': '本机主题缓存不可用',
  'Review by topic': '按主题查看', 'AI settings': 'AI 设置', Back: '返回', 'On demand': '按需', 'Prefetch one level': '预取一层',
  Before: '修改前', After: '修改后', 'Browse text': '分页阅读', 'Empty file': '空文件', Text: '原文',
  'This text exceeds 4 MiB or 100,000 lines.': '原文超过 4 MiB 或 10 万行。',
  'Open source': '打开内容', 'Return to original workspace': '回到原工作区', Open: '打开', 'Opening…': '正在打开…',
  'Compare two versions': '比较两个版本', File: '文件', Folder: '文件夹', Project: '项目', Document: '文档', Patch: '补丁',
  'Comparison': '版本对比', 'No text differences': '两个版本没有文本差异', 'No readable files': '没有可读文件',
  'Choose a file or drop it here': '选择文件或拖到这里', 'Choose a folder': '选择文件夹',
  'Read a project without Git history': '直接阅读项目内容，无需 Git 历史',
  'Public pull request': '公开的 GitHub PR 链接',
  'For private PRs, open a local .diff or .patch file.': '私有 PR 请打开本地 .diff 或 .patch 文件。',
  'Read only · Auto summaries may send samples to AI': '只读打开 · 自动总结可能向模型发送片段',
  'Loading text…': '正在读取原文…', 'source expired': '内容已过期，请重新打开。',
  'invalid GitHub pull request URL': '请输入有效的 GitHub PR 链接。', 'public GitHub pull request not found': '没有找到这个公开 PR。',
  'GitHub rate limit reached': '已达到 GitHub 匿名访问频率限制，请稍后再试或打开本地补丁。',
  'GitHub pull request diff too large': 'PR 超出读取范围，可尝试打开本地补丁。',
  'GitHub pull request diff incomplete': 'GitHub 返回的文件或行数不完整，请打开完整的本地补丁。',
  'GitHub pull request has no changes': '这个 PR 没有改动。', 'GitHub unavailable': '暂时无法访问 GitHub。',
  'select one file, one folder, or two of the same kind': '请选择一个文件或文件夹，比较时请选择两个同类来源。',
  'invalid or duplicate source path': '路径包含不支持的字符或重名文件。',
  'credential directories cannot be imported': '检测到凭据目录，已阻止导入。请选择其他文件夹。',
  'expected one unified diff, found multiple commits': '暂不支持多个提交的邮件补丁，请先导出为一份统一差异。',
  'patch exceeds 32 MiB, 10000 files or 500000 lines': '超过导入上限，每侧及生成的差异最多 32 MiB、1 万个文件或 50 万行。',
  'invalid unified diff': '补丁格式无效或内容不完整。', 'document exceeds the 32 MiB limit': '文档超过 32 MiB。',
  'expected UTF-8 text without NUL bytes': '请选择 UTF-8 文本或受支持的文档。', 'invalid or unsupported DOCX document': 'DOCX 文件无效或格式不支持。',
  'PDF extraction requires pdftotext (Poppler) on PATH': '请安装 Poppler 并将 pdftotext 加入 PATH，再重新启动 Diffrail。',
  'cannot read this PDF (invalid or encrypted)': '无法读取 PDF，文件可能已损坏或加密。',
  'no readable text in PDF (scanned pages require OCR)': 'PDF 中没有可提取的文本，扫描件请先进行 OCR。',
  'another source is opening': '正在打开另一个来源，请稍后再试。', 'too many open sources': '已达到同时打开的来源上限，请关闭一个导入的视图。',
  'Review method': '总结方式', 'Quick sample': '快速抽样', 'Smart overview': '智能概览', 'Every block': '逐块总结',
  'Context window': '模型上下文', 'Token budget': 'Token 预算',
  'Update changes': '更新变化', 'Review history': '审阅路径', 'Auto-update': '自动更新',
  'Browser default': '跟随浏览器', 'Estimate usage': '估算用量',
  'too many changes for full review': '改动超过 32,768 块或压缩后超过 32 MiB，请选择单个文件或缩小比较范围。',
  'A block or summary exceeds this model context. Choose a larger context or a smaller input.': '单块内容或合并摘要超出当前上下文，请选择更大的模型窗口或缩小范围。',
  'full review is not ready': '请先完成本地估算。',
  Scope: '总结范围', 'Current file': '当前文件', 'API base URL': '接口地址', Model: '模型',
  'Save locally': '保存到本机', 'Delete saved settings': '删除本机配置',
  'The key stays in memory and expires after 30 minutes of inactivity.': '密钥仅保留在内存中，闲置 30 分钟后失效。',
  'Generating sends filenames and change excerpts to this provider. Check for secrets first.': '生成时将把文件名和改动片段发到上方接口。请先检查是否包含敏感信息。',
  'Generate summary': '生成摘要', 'Clear key': '清除密钥', Stop: '停止',
  'invalid AI settings': '请检查 AI 设置。', 'invalid AI endpoint': '请填写 HTTPS 接口地址。本机服务也可用 HTTP。',
  'invalid AI model': '请填写有效的模型名称。', 'API key required for remote endpoints': '远程接口需要 API Key。',
  'invalid API key': '请检查 API Key，密钥不能包含空格。', 'invalid summary input': '无法生成有效的摘要输入。',
  'invalid AI response': '模型返回了不完整的内容，请检查模型和接口是否支持 JSON 输出。',
  'invalid summary groups': '模型返回的分组不完整或重复，请重试。', 'AI provider redirect blocked': '已阻止接口重定向，请直接填写最终地址。',
  'AI provider rejected the API key': '接口拒绝了密钥，请检查 API Key。', 'AI provider rate limit reached': '已触发服务限流，请稍后再试。',
  'AI provider rejected the request': '接口拒绝了请求，请检查模型名及 JSON 输出支持。',
  'AI response too large': '模型返回的内容过长。', 'AI request timed out': '模型请求超时。', 'AI provider unreachable': '无法连接模型接口。',
  'AI session expired': '会话已失效，请核对设置后重试。', 'too many AI sessions': 'AI 会话已满，请先在其他标签页结束会话。',
  'no eligible changes': '没有可总结的文本改动。二进制、常见密钥文件和不支持的格式会跳过。',
  'unable to read changes': '无法读取这些改动，请刷新后重试。', 'summary interrupted': '读取已中断。',
  'summary in progress': '正在生成该摘要，请稍后再试。', 'summary limit reached': '此会话已达摘要上限，请缩小范围后重新生成。',
  'context deadline exceeded': '请求超时。', 'context canceled': '请求已取消。',
  'Browse changed lines': '分页查看改动', 'Summarize file': '总结当前文件', 'Source': '原文',
  'Previous file': '上一个文件', 'Next file': '下一个文件', 'First page': '首页', 'Last page': '末页',
  'Previous page': '上一页', 'Next page': '下一页', 'Changed lines': '改动原文',
  'Read only': '只读', 'Auto-refresh': '自动刷新', Live: '实时', Paused: '已暂停', Refresh: '刷新',
  Unified: '统一', Split: '并排', Shortcuts: '快捷键', Settings: '设置', Theme: '外观',
  System: '跟随系统', Light: '浅色', Dark: '深色', Language: '语言', 'Context lines': '上下文行数',
  Compare: '比较范围', 'All changes': '全部改动', Staged: '已暂存', Unstaged: '未暂存',
  Close: '关闭', 'Filter files': '筛选文件', 'Hide reviewed': '隐藏已读文件', 'Changed files': '改动文件',
  Reviewed: '已读', 'Toggle files': '切换文件栏', 'Copy path': '复制路径', 'Path copied': '已复制路径',
  'Previous hunk': '上一处改动', 'Next hunk': '下一处改动', 'Wrap lines': '自动换行', 'Edit file': '编辑文件',
  Edit: '编辑', 'Mark reviewed': '切换已读状态', Cancel: '取消', Save: '保存', Diff: '差异',
  'Working tree': '工作区', 'Working file': '工作区文件', Index: '暂存区', 'Empty tree': '空目录树',
  'File changed on disk. Your draft is still here.': '磁盘文件已更改，草稿已保留。请先复制草稿再重新载入。',
  'Copy draft': '复制草稿', 'Draft copied': '草稿已复制', Reload: '重新载入',
  Files: '文件', 'Keyboard shortcuts': '键盘快捷键',
  'Next / previous file': '下一个或上一个文件', 'Next / previous hunk': '下一处或上一处改动',
  'Toggle split view': '切换并排与统一视图', 'Next unread file': '下一个未读文件',
  'Close or cancel': '关闭或取消', 'Save edits': '保存修改', 'Saved': '已保存',
  'No matching files': '没有匹配的文件', 'Everything reviewed': '全部已读',
  'Working tree clean': '工作区没有改动', 'No staged changes': '没有已暂存的改动',
  'No unstaged changes': '没有未暂存的改动', 'New changes will appear here.': '有新改动时会自动显示在这里。',
  'Binary file': '二进制文件', 'Text preview unavailable.': '无法预览文本差异。', 'No line changes': '没有文本行变化',
  'Preview unavailable': '无法预览', 'Unable to refresh': '刷新失败', 'Loading changes…': '正在读取改动…',
  'Open the complete link from the Diffrail terminal.': '请打开 Diffrail 终端里显示的完整链接。',
  'Cannot reach Diffrail. Check that the local process is running.': '无法连接 Diffrail，请检查本地进程是否仍在运行。',
  'The file changed. Refresh and try again.': '文件已更改，请刷新后重试。',
  'Clipboard unavailable': '无法访问剪贴板', 'Discard your unsaved edits?': '放弃未保存的修改吗？',
  'Preview exceeds 4 MiB or 100,000 lines.': '补丁超过 4 MiB 或 10 万行，无法预览。',
  'No newline at end of file': '文件末尾没有换行符', 'Go to line': '转到行',
  'file exceeds the 2 MiB editing limit': '文件超过 2 MiB，无法编辑',
  'only UTF-8 text can be edited': '只能编辑 UTF-8 文本', 'only regular files can be edited': '只能编辑普通文件',
  'mixed or unsupported line endings': '换行格式混合或不支持', 'file is read-only': '文件只读',
  'patch is not UTF-8': '补丁内容不是 UTF-8 文本', 'Failed to access this file.': '无法读写此文件。',
  'New file': '新文件', Added: '新增', Deleted: '已删除', Modified: '已修改', Renamed: '已重命名',
  'Copy line reference': '复制文件路径与行号', 'Line reference copied': '已复制文件路径与行号',
  'Large patches use horizontal scrolling': '大补丁使用横向滚动',
  'Type changed': '类型更改', Conflict: '合并冲突', 'No other unread files': '没有其他未读文件',
};

export const readPref = (key, fallback) => {
  try { return sessionStorage.getItem(key) ?? fallback; } catch { return fallback; }
};
export function remember(key, value) {
  try { sessionStorage.setItem(key, value); } catch { /* Storage is optional. */ }
}
const preference = readPref('lang', 'auto');
export const language = ['zh', 'en'].includes(preference) ? preference : navigator.language.startsWith('zh') ? 'zh' : 'en';
const readingErrors = {
  'no eligible changes': ['没有可总结的文本。', 'No eligible text.'],
  'unable to read changes': ['无法读取这些内容。', 'Could not read this material.'],
  'too many changes for full review': ['超过逐块总结上限，请缩小范围。', 'Too much text for a full review. Select a smaller scope.'],
};
export function t(key) {
  if (Object.hasOwn(readingErrors, key) && document.body?.classList.contains('reading')) {
    return readingErrors[key][language === 'zh' ? 0 : 1];
  }
  return language === 'zh' && Object.hasOwn(zh, key) ? zh[key] : key;
}

export function setupUI() {
  document.documentElement.lang = language === 'zh' ? 'zh-CN' : 'en';
  document.querySelectorAll('[data-icon]').forEach(node => node.append(icon(node.dataset.icon)));
  document.querySelectorAll('[data-t]').forEach(node => node.textContent = t(node.dataset.t));
  for (const node of document.querySelectorAll('[data-tip]')) {
    const label = t(node.dataset.tip);
    node.setAttribute('aria-label', label);
    if (node.matches('button,select,[role="img"]')) {
      node.title = label + (node.dataset.key ? '  (' + node.dataset.key + ')' : '');
    }
  }
  $('filter').placeholder = t('Filter files');
  const commands = [
    ['J K', 'Next / previous file'], ['N P', 'Next / previous hunk'], ['V', 'Mark reviewed'],
    ['U', 'Next unread file'], ['/', 'Filter files'], ['B', 'Toggle files'], ['D', 'Toggle split view'],
    ['W', 'Wrap lines'], ['R', 'Refresh'], ['Alt E', 'Explain selection'], ['E', 'Edit file'],
    ['Ctrl/⌘ S', 'Save edits'], ['Esc', 'Close or cancel'],
  ];
  for (const [combo, title] of commands) {
    const row = element('div', '', t(title));
    row.dataset.combo = combo;
    const keys = element('span');
    keys.append(...combo.split(' ').map(s => element('kbd', '', s)));
    row.append(keys);
    $('commands').append(row);
  }
}

let toastTimer;
export function toast(text) {
  $('toast').textContent = t(text);
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $('toast').hidden = true, 3200);
}

export async function copy(value, message) {
  try {
    await navigator.clipboard.writeText(value);
    toast(message);
  } catch {
    toast('Clipboard unavailable');
  }
}
