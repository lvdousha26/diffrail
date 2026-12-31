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
const fileControls = '.topic-more, .topic-pager';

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
  selections = new WeakMap();

  get current() {
    return this.selections.get(this.groups);
  }

  // Selection survives leaving the panel or visiting a child. A line can
  // belong to several topics, but only one of them should show its detail.
  activate(node) {
    // Review risks also use enter() for navigation, outside the topic tree.
    if (!this.groups || node?.outdated || node && !this.groups.includes(node)) return;
    if (node) this.selections.set(this.groups, node);
    this.rows.forEach((row, i) => {
      const active = this.groups[i] === node;
      row.classList.toggle('current', active);
      if (!active) row.querySelector('.topic-files.expanded')?.dispatchEvent(new Event('collapse'));
      if (!active && this.groups[i].paper?.open) {
        this.groups[i].paper.open = false;
        row.querySelector('.paper-toggle')?.setAttribute('aria-expanded', false);
        row.querySelector('.paper-links')?.remove();
      }
    });
  }

  followFile() {
    if (!this.groups) return;
    const current = this.current;
    const match = this.targets.find(t => !t.node.outdated && t.path === this.path);
    if (current && !current.outdated && (!match || this.targets[this.groups.indexOf(current)]?.path === this.path)) return;
    this.activate(match?.node || this.groups.find(node => !node.outdated));
  }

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
    // Capture before Source or a drill button replaces the current list.
    const choose = event => {
      const i = this.rows.indexOf(event.target.closest('.topic'));
      if (i < 0) return;
      const node = this.groups[i];
      if (this.hover && (this.visibleNode(this.hover.node) !== node || event.target.closest(fileControls))) this.clear();
      if (this.current !== node) {
        if (event.type === 'click' && event.detail) this.wheelPoint = { x: event.clientX, y: event.clientY };
        this.activate(node);
      }
    };
    scroll.addEventListener('click', choose, true);
    scroll.addEventListener('focusin', event => {
      if (event.target.matches(':focus-visible')) choose(event);
    }, true);
    scroll.addEventListener('wheel', event => {
      if (!this.groups || this.content.inert || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey ||
          event.target.closest('input, select, textarea, .topic-ask, #review-risks') || Math.abs(event.deltaY) <= Math.abs(event.deltaX)) return;
      // A wheel step can arrive before the 180 ms preview timer fires.
      const hovered = this.visibleNode(this.hover?.node);
      const current = this.groups.indexOf(this.groups.includes(hovered) ? hovered : this.current);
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
      const i = this.rows.indexOf(event.target.closest('.topic'));
      if (i >= 0 && event.target.closest('.topic-meta button')) return;
      this.wheelPoint = null;
      if (i < 0) this.leave();
      else if (!this.groups[i]?.outdated && (this.visibleNode(this.hover?.node) !== this.groups[i] || this.current !== this.groups[i])) {
        this.enter(this.targets[i], false, event);
      }
    };
    scroll.onpointerleave = () => {
      this.wheelPoint = null;
      this.leave();
    };
  }

  select(path) {
    const changed = this.path !== path;
    if (this.hover?.path !== path) this.clear();
    this.path = path;
    this.index();
    if (changed) this.followFile();
  }

  index() {
    this.targets = this.groups?.map(node => targetFor(node, this.path)) || [];
  }

  // An inline child owns its line target, but wheel steps and highlighting
  // still operate on the visible parent cards.
  visibleNode(node) {
    return node && (this.groups?.find(group => group.groups?.includes(node)) ?? node);
  }

  render(groups) {
    if (groups !== this.groups) {
      this.clear();
      this.wheelPoint = null;
      this.groups = groups;
      this.index();
    }
    if (this.visibleNode(this.hover?.node)?.outdated || this.visibleNode(this.jump?.node)?.outdated) this.clear();
    if (this.hover) this.related?.(this.hover.node.paths || [this.hover.path]);
    this.rows = groups ? [...this.content.querySelectorAll('.topics > li')] : [];
    if (this.current && !this.current.outdated) this.activate(this.current);
    else this.followFile();
    this.rows.forEach((row, i) => {
      const node = groups[i];
      if (node.outdated) return;
      row.classList.toggle('linked', this.marked.includes(node));
      row.onpointerenter = event => {
        if (!this.wheelPoint && event.pointerType !== 'touch' && this.visibleNode(this.hover?.node) !== node &&
            !row.querySelector('.topic-ask')) this.enter(this.targets[i], false, event);
      };
      row.onpointerleave = () => {
        if (!this.wheelPoint && this.rows[i] === row) this.leave();
      };
      row.onclick = event => {
        if (this.rows[i] !== row) return;
        const link = event.target.closest('.topic-file');
        if (!link) return;
        this.enter(targetFor(node, link.dataset.path), true);
      };
    });
  }

  mark(targets, reveal = false) {
    this.marked = targets.map(t => this.visibleNode(t.node));
    this.rows.forEach((row, i) => {
      const match = this.marked.includes(this.groups[i]);
      row.classList.toggle('linked', match);
    });
    if (reveal && this.marked.length) {
      if (!this.marked.includes(this.current)) this.activate(this.marked[0]);
      this.rows[this.groups.indexOf(this.current)]?.scrollIntoView({ block: 'nearest' });
    }
  }

  enter(target, immediate = false, pointer) {
    this.leave();
    this.hover = target;
    this.mark([target]);
    this.related?.(target.node.paths || [target.path]);
    const preview = async () => {
      const node = this.visibleNode(target.node);
      const row = this.rows[this.groups?.indexOf(node)];
      const action = pointer && row?.querySelector('.topic-meta button:hover');
      // An accordion change can put a different button under a stationary
      // mouse. Wait for real pointer movement before previewing another row.
      if (pointer && this.current !== node) {
        this.wheelPoint = { x: pointer.clientX, y: pointer.clientY };
        // Both a larger title and a collapsing neighbor can displace an
        // action under the pointer. Keep the target still until clicked.
        if (action && this.path !== target.path) return this.leave();
      }
      if (action?.closest(fileControls)) return this.leave();
      // We can still highlight lines in the visible file without a reflow.
      if (!action) this.activate(node);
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
