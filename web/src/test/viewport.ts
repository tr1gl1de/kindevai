// jsdom has no layout and no window.matchMedia: this stub answers min-width/max-width queries for a given width so
// components that switch behaviour by viewport (KIN-136 shell modes) can be tested. Call the returned restore().
export function stubViewport(width: number): () => void {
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
      matches: matches(query),
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList;
  return () => {
    if (had) window.matchMedia = previous;
    else delete (window as { matchMedia?: unknown }).matchMedia;
  };
}
