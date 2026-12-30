// Only the visible node can request its immediate children. A completed
// prefetch never visits its own descendants. The single in-flight request
// can be promoted to a foreground load when its row is opened.
export class SummaryTree {
  trail = [{ id: 'root' }];
  prefetch = false;
  paused = false;

  constructor(load, render, usage, invalidate) {
    Object.assign(this, { load, render, usage, invalidate });
  }

  get current() {
    return this.trail.at(-1);
  }

  mode(enabled) {
    this.prefetch = enabled;
    if (!enabled && this.background) this.stop();
    else if (enabled && this.current.groups) this.resume();
    else this.render();
  }

  get background() {
    return this.job && this.job.node !== this.current;
  }

  visit(node) {
    if (this.trail.length >= 4 || node.outdated) return;
    if (this.job && this.job.node !== node) this.abort();
    this.trail.push(node);
    this.resume();
  }

  page(index) {
    const node = this.current;
    if (!this.local || index < 0 || index >= node.pages || index === node.page) return;
    this.abort();
    node.groups = null;
    node.page = index;
    this.resume();
  }

  back(index = this.trail.length - 2) {
    if (!Number.isInteger(index) || index < 0 || index >= this.trail.length - 1) return;
    this.abort();
    this.trail.length = index + 1;
    this.render();
  }

  abort() {
    if (!this.job) return;
    this.job.controller.abort();
    this.job = null;
    if (!this.local) this.usage.interrupted++;
  }

  stop() {
    this.paused = true;
    this.abort();
    this.render();
  }

  resume() {
    this.paused = false;
    this.current.error = null;
    this.pump();
  }

  pump() {
    if (!this.job && !this.paused) {
      const node = !this.current.groups ? this.current : this.prefetch && this.trail.length < 4 &&
        this.current.groups.find(child => child.expandable && !child.outdated && !child.groups && !child.error);
      if (node) {
        this.job = { node, controller: new AbortController() };
        this.run(this.job);
      }
    }
    this.render();
  }

  async run(job) {
    const { node, controller } = job;
    try {
      const result = await this.load(node.id, controller.signal, node.page || 0);
      if (job !== this.job) return;
      node.groups = result.groups;
      if (result.pages) {
        node.pages = result.pages;
        node.page ??= 0;
      }
      if (!result.cached) this.record(result.usage);
    } catch (e) {
      if (job !== this.job) return;
      if (e.requested) this.record(e.usage);
      if (e.status === 409 || e.status === 410) {
        this.job = null;
        this.invalidate(e);
        return;
      }
      node.error = e.message;
      this.paused = true;
    }
    this.job = null;
    this.pump();
  }

  record(usage) {
    this.usage.calls++;
    if (!usage) this.usage.unknown++;
    else for (const key of ['total', 'prompt', 'completion']) this.usage[key] += usage[key];
  }
}
