export const $ = id => document.getElementById(id);
export function element(tag, cls, text) {
  const el = document.createElement(tag);
  if (cls) el.className = cls;
  if (text != null) el.textContent = text;
  return el;
}

const paths = {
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
  'Review by topic': '按主题查看改动', 'AI settings': 'AI 设置', Back: '返回', 'On demand': '按需', 'Prefetch one level': '预取一层',
  'Review method': '总结方式', 'Quick sample': '快速抽样', 'Every block': '逐块总结', 'Token budget': 'Token 预算',
  'Update changes': '更新变化', 'Review history': '审阅路径', 'Auto-update': '自动更新',
  'Browser default': '跟随浏览器', 'Estimate usage': '估算用量',
  'too many changes for full review': '改动超过 32,768 块或压缩后超过 32 MiB，请选择单个文件或缩小比较范围。',
  'full review is not ready': '请先完成本地估算。',
  Scope: '总结范围', 'Current file': '当前文件', 'API base URL': '接口地址', Model: '模型',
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
  'AI session expired': '会话已失效，请重新填写密钥。', 'too many AI sessions': 'AI 会话已满，请先在其他标签页清除密钥。',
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
  Files: '文件', Hunks: '改动块', Review: '标为已读', 'Keyboard shortcuts': '键盘快捷键',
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
export const t = key => language === 'zh' ? zh[key] ?? key : key;

export function setupUI() {
  document.documentElement.lang = language === 'zh' ? 'zh-CN' : 'en';
  document.querySelectorAll('[data-icon]').forEach(node => node.append(icon(node.dataset.icon)));
  document.querySelectorAll('[data-t]').forEach(node => node.textContent = t(node.dataset.t));
  for (const node of document.querySelectorAll('[data-tip]')) {
    const label = t(node.dataset.tip);
    node.setAttribute('aria-label', label);
    if (node.matches('button,select')) {
      node.title = label + (node.dataset.key ? '  (' + node.dataset.key + ')' : '');
    }
  }
  $('filter').placeholder = t('Filter files');
  const commands = [
    ['J K', 'Next / previous file'], ['N P', 'Next / previous hunk'], ['V', 'Mark reviewed'],
    ['U', 'Next unread file'], ['/', 'Filter files'], ['B', 'Toggle files'], ['D', 'Toggle split view'],
    ['W', 'Wrap lines'], ['R', 'Refresh'], ['E', 'Edit file'], ['Ctrl/⌘ S', 'Save edits'], ['Esc', 'Close or cancel'],
  ];
  for (const [combo, title] of commands) {
    const row = element('div', '', t(title));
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
