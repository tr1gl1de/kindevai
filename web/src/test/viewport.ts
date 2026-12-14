// jsdom has no layout and no window.matchMedia: this stub answers min-width/max-width queries for a given width so
// components that switch behaviour by viewport (KIN-136 shell modes) can be tested. Call the returned restore();
// restore.resize(width) changes the window's width and tells the listeners (wrap it in act).
export function stubViewport(initial: number): (() => void) & { resize: (width: number) => void } {
  let width = initial;
  const listeners = new Set<() => void>();
  const had = Object.prototype.hasOwnProperty.call(window, "matchMedia");
  const previous = window.matchMedia;
  const matches = (query: string) =>
    query.split(/\s+and\s+/).every((part) => {
      const min = /min-width:\s*([\d.]+)px/.exec(part);
      if (min) return width >= Number(min[1]);
      const max = /max-width:\s*([\d.]+)px/.exec(part);
      if (max) return width <= Number(max[1]);
      return false;
    });
  window.matchMedia = (query: string) =>
    ({
      get matches() {
        return matches(query);
      },
      media: query,
      onchange: null,
      addEventListener: (_: string, fn: () => void) => listeners.add(fn),
      removeEventListener: (_: string, fn: () => void) => listeners.delete(fn),
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as unknown as MediaQueryList;
  const restore = () => {
    if (had) window.matchMedia = previous;
    else delete (window as { matchMedia?: unknown }).matchMedia;
  };
  return Object.assign(restore, {
    resize: (w: number) => {
      width = w;
      for (const fn of listeners) fn();
    },
  });
}

/**
 * jsdom has no ResizeObserver: this stub reports the given width for every observed element at once and on
 * resize(width) (KIN-179: DataTable picks its card layout by its container's width). Call restore() after.
 */
export function stubContainerWidth(width: number): { resize: (width: number) => void; restore: () => void } {
  const had = Object.prototype.hasOwnProperty.call(window, "ResizeObserver");
  const previous = window.ResizeObserver;
  const observers = new Set<{ cb: ResizeObserverCallback; els: Set<Element>; self: ResizeObserver }>();
  let current = width;
  const report = (o: { cb: ResizeObserverCallback; els: Set<Element>; self: ResizeObserver }) =>
    o.cb(
      [...o.els].map((target) => ({ target, contentRect: { width: current } }) as unknown as ResizeObserverEntry),
      o.self,
    );
  window.ResizeObserver = class {
    private o: { cb: ResizeObserverCallback; els: Set<Element>; self: ResizeObserver };
    constructor(cb: ResizeObserverCallback) {
      this.o = { cb, els: new Set(), self: this as unknown as ResizeObserver };
      observers.add(this.o);
    }
    observe(el: Element) {
      this.o.els.add(el);
      report(this.o);
    }
    unobserve(el: Element) {
      this.o.els.delete(el);
    }
    disconnect() {
      observers.delete(this.o);
    }
  } as unknown as typeof ResizeObserver;
  return {
    resize: (w: number) => {
      current = w;
      for (const o of observers) report(o);
    },
    restore: () => {
      if (had) window.ResizeObserver = previous;
      else delete (window as { ResizeObserver?: unknown }).ResizeObserver;
    },
  };
}
