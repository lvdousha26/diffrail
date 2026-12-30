// The server supplies one ordered set of inclusive old/new ranges per
// file. A missing set means the whole file belongs to this topic.
function includesLine(ranges, side, n) {
  let low = 0, high = ranges.length;
  while (low < high) {
    const mid = (low + high) >> 1;
    if (ranges[mid][side + 1] < n) low = mid + 1;
    else high = mid;
  }
  return low < ranges.length && ranges[low][side] <= n;
}

export function targetFor(node, active) {
  const paths = node.paths || [node.path];
  const current = paths.indexOf(active);
  const file = current >= 0 ? current : paths.indexOf(node.path);
  const path = paths[file];
  const ranges = node.ranges?.[file];
  const old = ranges?.filter(r => r[0]);
  const added = ranges?.filter(r => r[2]);
  const first = ranges?.[0];
  const line = first && { old: first[0], new: first[2] };
  function matches(kind, number) {
    if (!number || kind !== 'add' && kind !== 'del') return false;
    if (!ranges?.length) return true;
    return kind === 'del' ? includesLine(old, 0, number) : includesLine(added, 2, number);
  }
  return { node, path, file, line, matches };
}

const linkedLines = '.add, .del, .read-line';

function matchesCell(target, cell) {
  const { old, line } = cell.dataset;
  return old ? target.matches('del', +old) : target.matches('add', +line);
}

// Keep just the visible level indexed. Virtual patch rows can be replaced
// on every scroll, so code events are delegated to their stable parent.
export class HoverLinks {
  rows = [];
  targets = [];
  marked = [];

  constructor(patch, content, show) {
    Object.assign(this, { patch, content, show });
    patch.onpointerover = event => {
      if (event.pointerType === 'touch' || !this.groups) return;
      const cell = event.target.closest(linkedLines);
      if (cell?.contains(event.relatedTarget)) return;
      this.mark(cell ? this.targets.filter(t => !t.node.outdated && t.path === this.path && matchesCell(t, cell)) : [], true);
    };
    patch.onpointerleave = () => this.mark([]);
  }

  select(path) {
    if (this.hover?.path !== path) this.clear();
    this.path = path;
    this.index();
  }

  index() {
    this.targets = this.groups?.map(node => targetFor(node, this.path)) || [];
  }

  render(groups) {
    if (groups !== this.groups) {
      this.clear();
      this.groups = groups;
      this.index();
    }
    if (this.hover?.node.outdated) this.clear();
    this.rows = groups ? [...this.content.querySelectorAll('.topics > li')] : [];
    this.rows.forEach((row, i) => {
      const node = groups[i];
      if (node.outdated) return;
      row.classList.toggle('linked', this.marked.includes(node));
      row.onpointerenter = event => {
        if (event.pointerType !== 'touch' && this.hover?.node !== node) this.enter(this.targets[i]);
      };
      row.onpointerleave = () => {
        if (this.rows[i] === row) this.clear();
      };
    });
  }

  mark(targets, reveal = false) {
    this.marked = targets.map(t => t.node);
    let first;
    this.rows.forEach((row, i) => {
      const match = this.marked.includes(this.groups[i]);
      if (match) first ??= row;
      row.classList.toggle('linked', match);
    });
    if (reveal) first?.scrollIntoView({ block: 'nearest' });
  }

  enter(target) {
    this.clear();
    this.hover = target;
    this.mark([target]);
    this.timer = setTimeout(async () => {
      const request = this.request = new AbortController();
      await this.show(target, request.signal);
      if (request.signal.aborted || this.path !== target.path) return;
      for (const cell of this.patch.querySelectorAll(linkedLines)) {
        if (matchesCell(target, cell)) cell.classList.add('linked');
      }
    }, 180);
  }

  clear() {
    if (!this.hover && !this.marked.length) return;
    clearTimeout(this.timer);
    this.request?.abort();
    this.hover = this.request = null;
    this.mark([]);
    for (const cell of this.patch.querySelectorAll('.linked')) cell.classList.remove('linked');
  }
}
