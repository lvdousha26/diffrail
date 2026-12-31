// Only the visible node can request its immediate children. A completed
// prefetch never visits its own descendants. The single in-flight request
// can be promoted to a foreground load when its row is opened.
export class SummaryTree {
  trail = [{ id: 'root' }];
  prefetch = false;
  twoLevels = false;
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
    if (!this.local && !this.cacheOnly) this.usage.interrupted++;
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

  // Generation in a restored tree authorizes only the chosen branch.
  // Going back to a cached parent leaves its other children local-only.
  get cacheOnly() {
    return this.restored && !this.trail.some(node => node.authorized);
  }

  generate() {
    if (!this.current.missing || this.job) return;
    this.current.authorized = true;
    this.current.missing = false;
    this.resume();
  }

  pump() {
    if (!this.job && !this.paused) {
      const node = !this.current.groups ? !this.current.missing && this.current :
        // The root already spent its single request. Even a short paper
        // with only valid leaves must wait for an explicit drill-down.
        !this.cacheOnly && this.prefetch && !(this.twoLevels && this.trail.length === 1) && this.trail.length < 4 &&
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
      const result = await this.load(node.id, controller.signal, node.page || 0, !!this.cacheOnly);
      if (job !== this.job) return;
      if (result.miss) node.missing = true;
      else node.groups = result.groups;
      if (result.pages) {
        node.pages = result.pages;
        node.page ??= 0;
      }
      if (!result.miss && !result.cached) this.record(result.usage);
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
