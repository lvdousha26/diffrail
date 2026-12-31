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
    if (kind === 'add' && node.paper?.links?.some(link => number >= link.line && number <= (link.end || link.line))) return true;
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

// A mouse notch usually arrives as one large delta. A trackpad swipe
// produces many small events and a long tail of inertial movement.
export class WheelSteps {
  read({ deltaMode, deltaY, timeStamp }) {
    const direction = Math.sign(deltaY);
    if (this.direction !== direction || timeStamp - this.last > 140) {
      this.direction = direction;
      this.pixels = 0;
    }
    this.last = timeStamp;
    if (deltaMode || (!this.pixels && Math.abs(deltaY) >= 80)) return direction;
    if (this.pixels >= 44) return 0;
    this.pixels += Math.abs(deltaY);
    return this.pixels >= 44 ? direction : 0;
  }
}

// Keep just the visible level indexed. Virtual patch rows can be replaced
// on every scroll, so code events are delegated to their stable parent.
export class HoverLinks {
  rows = [];
  targets = [];
  marked = [];

  constructor(patch, content, show, related) {
    Object.assign(this, { patch, content, show, related });
    patch.onpointerover = event => {
      if (event.pointerType === 'touch' || !this.groups) return;
      const cell = event.target.closest(linkedLines);
      if (cell?.contains(event.relatedTarget)) return;
      this.mark(cell ? this.targets.filter(t => !t.node.outdated && t.path === this.path && matchesCell(t, cell)) : [], true);
    };
    patch.onpointerleave = () => this.mark([]);
  }

  bindScroll(scroll) {
    const steps = new WheelSteps();
    scroll.addEventListener('wheel', event => {
      if (!this.groups || this.content.inert || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey ||
          event.target.closest('input, select, textarea, .topic-ask, #review-risks') || Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return;
      const current = this.groups.indexOf(this.hover?.node);
      const direction = Math.sign(event.deltaY);
      let next = current < 0 ? (direction > 0 ? 0 : this.rows.length - 1) : current + direction;
      while (this.groups[next]?.outdated) next += direction;
      // Scrolling the next row under a stationary pointer must not
      // immediately switch the preview back to the row under the cursor.
      this.wheelPoint = { x: event.clientX, y: event.clientY };
      if (!this.groups[next]) return;
      if (current >= 0) {
        const row = this.rows[current].getBoundingClientRect();
        const area = scroll.getBoundingClientRect();
        if (row.height > area.height && (direction > 0 ? row.bottom > area.bottom + 1 : row.top < area.top - 1)) return;
      }
      event.preventDefault();
      if (!steps.read(event)) return;
      this.enter(this.targets[next], true);
      this.rows[next].scrollIntoView({ block: 'nearest' });
    }, { passive: false });
    scroll.onpointermove = event => {
      const point = this.wheelPoint;
      if (!point || event.pointerType === 'touch' || event.target.closest('.topic-ask') ||
          Math.abs(point.x - event.clientX) + Math.abs(point.y - event.clientY) < 3) return;
      this.wheelPoint = null;
      const i = this.rows.indexOf(event.target.closest('.topic'));
      if (i < 0) this.leave();
      else if (this.hover?.node !== this.groups[i]) this.enter(this.targets[i]);
    };
    scroll.onpointerleave = () => {
      this.wheelPoint = null;
      this.leave();
    };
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
      this.wheelPoint = null;
      this.groups = groups;
      this.index();
    }
    if (this.hover?.node.outdated || this.jump?.node.outdated) this.clear();
    if (this.hover) this.related?.(this.hover.node.paths || [this.hover.path]);
    this.rows = groups ? [...this.content.querySelectorAll('.topics > li')] : [];
    this.rows.forEach((row, i) => {
      const node = groups[i];
      if (node.outdated) return;
      row.classList.toggle('linked', this.marked.includes(node));
      row.onpointerenter = event => {
        if (!this.wheelPoint && event.pointerType !== 'touch' && this.hover?.node !== node &&
            !row.querySelector('.topic-ask')) this.enter(this.targets[i]);
      };
      row.onpointerleave = () => {
        if (!this.wheelPoint && this.rows[i] === row) this.leave();
      };
      row.onclick = event => {
        const link = event.target.closest('.topic-file');
        if (!link) return;
        this.wheelPoint = null;
        this.enter(targetFor(node, link.dataset.path), true);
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

  enter(target, immediate = false) {
    this.leave();
    this.hover = target;
    this.mark([target]);
    this.related?.(target.node.paths || [target.path]);
    const preview = async () => {
      this.request?.abort();
      this.jump = immediate ? target : null;
      const request = this.request = new AbortController();
      await this.show(target, request.signal);
      if (request.signal.aborted) return;
      this.jump = null;
      if (this.hover !== target || this.path !== target.path) return;
      for (const cell of this.patch.querySelectorAll(linkedLines)) {
        if (matchesCell(target, cell)) cell.classList.add('linked');
      }
    };
    if (immediate) preview();
    else this.timer = setTimeout(preview, 180);
  }

  clear() {
    this.jump = null;
    this.leave();
  }

  // Moving into the code clears transient highlights, but a deliberate
  // wheel step or click must still finish locating its line or excerpt.
  leave() {
    if (!this.hover && !this.marked.length && !this.request) return;
    clearTimeout(this.timer);
    if (!this.jump) {
      this.request?.abort();
      this.request = null;
    }
    if (this.hover) this.related?.();
    this.hover = null;
    this.mark([]);
    for (const cell of this.patch.querySelectorAll('.linked')) cell.classList.remove('linked');
  }
}
