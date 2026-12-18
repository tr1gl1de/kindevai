// KIN-434: Radix measures a box in a form (its hidden input takes the box's size) with ResizeObserver, which jsdom lacks.
// This one never reports, so code that measures widths behaves as without it; test/viewport.ts stubContainerWidth
// replaces it where a test needs a width.
if (typeof window !== "undefined" && typeof window.ResizeObserver === "undefined") {
  window.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}
