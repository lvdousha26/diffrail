import { element, icon } from './ui.mjs';
import { tr } from './summary-view.mjs';

const roles = {
  claim: tr('论点', 'Claim'),
  method: tr('方法', 'Method'),
  evidence: tr('实验证据', 'Evidence'),
  limit: tr('局限', 'Limitations'),
  figure: tr('图表', 'Figures'),
};

function pdfButton(ref, openPDF) {
  const btn = element('button', 'paper-pdf', tr('第 ' + ref.page + ' 页', 'p. ' + ref.page));
  btn.prepend(icon('file'));
  btn.title = ref.role === 'figure' ? tr('查看原页，可选区读图', 'View original page and select a figure to read') :
    tr('在原版 PDF 中查看', 'Show in original PDF');
  btn.setAttribute('aria-label', btn.title + ' · ' + btn.textContent);
  btn.onclick = () => openPDF(ref);
  return btn;
}

function citation(node, ref, index, openReference, openPDF) {
  const row = element('div', 'paper-link');
  row.dataset.role = ref.role;
  const body = element('button', 'paper-source');
  body.dataset.citation = index;
  const span = ref.end > ref.line ? ref.line + '–' + ref.end : ref.line;
  const location = tr('第 ' + span + ' 行', 'L' + span);
  const detail = [ref.local ? tr('本机匹配', 'Local match') : '', ref.section, location].filter(Boolean).join(' · ');
  body.append(element('span', 'paper-note', ref.note), element('span', 'paper-place', detail));
  body.title = tr('定位到原文', 'Go to source') + ' · ' + detail;
  body.onclick = () => openReference(node, {
    documentSource: true, path: node.path, file: 0, page: ref.sourcePage || 0, new: ref.line, end: ref.end,
  });
  row.append(body);
  if (ref.page) {
    const btn = pdfButton(ref, openPDF);
    btn.dataset.citation = index;
    row.append(btn);
  }
  return row;
}

function sourcesFor(node, openReference, openPDF) {
  const panel = element('div', 'paper-links');
  const links = node.paper.links || [];
  const missing = [];
  for (const [role, label] of Object.entries(roles)) {
    const group = element('div', 'paper-group');
    links.forEach((ref, index) => {
      if (ref.role === role) group.append(citation(node, ref, index, openReference, openPDF));
    });
    if (group.childElementCount) {
      group.prepend(element('span', 'paper-role', label));
      panel.append(group);
    } else if (role !== 'figure') missing.push(label);
  }
  if (missing.length) panel.append(element('div', 'paper-missing',
    tr('当前范围未找到' + missing.join('、') + '的出处。', 'No source in this scope for ' + missing.join(', ') + '.')));
  if (links.length) panel.append(element('div', 'paper-check',
    tr('请核对原文。模型关联和本机匹配均为线索。', 'Check the source to verify model links and local matches.')));
  return panel;
}

// Keep citations separate from the tree partition. One experiment may
// support multiple claims, even when each source block has one parent.
export function mountPaper(list, nodes, openReference, openPDF) {
  nodes.forEach((node, i) => {
    if (!node.paper || node.outdated) return;
    const row = list.children[i];
    const meta = row.querySelector('.topic-meta');
    const toggle = element('button', 'paper-toggle', tr('论据与出处', 'Evidence & sources'));
    toggle.append(icon('down'));
    meta.prepend(toggle);
    if (node.paper.page) {
      const first = node.ranges?.[0]?.[0];
      toggle.after(pdfButton({ page: node.paper.page, line: first?.[2] || node.new, end: first?.[3] }, openPDF));
    }
    function render() {
      toggle.setAttribute('aria-expanded', !!node.paper.open);
      if (node.paper.open) meta.after(sourcesFor(node, openReference, openPDF));
      else row.querySelector('.paper-links')?.remove();
    }
    toggle.onclick = () => {
      node.paper.open = !node.paper.open;
      render();
      if (node.paper.open) row.scrollIntoView({ block: 'nearest' });
    };
    render();
  });
}
