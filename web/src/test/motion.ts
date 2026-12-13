import { vi } from "vitest";

export interface Played {
  el: Element;
  from: Keyframe;
  to: Keyframe;
  options: KeyframeAnimationOptions;
}

/**
 * jsdom has neither the Web Animations API nor the popover API: records what ui/motion plays, and answers the
 * reduced-motion query. `leave()` ends the animation of a dialog that is leaving. Call restore() after.
 */
export function stubMotion({ reduced = false } = {}) {
  const played: Played[] = [];
  let leave = () => {};
  const proto = HTMLElement.prototype as unknown as Record<string, unknown>;
  const stubs: Record<string, unknown> = {
    animate(this: Element, [from, to]: Keyframe[], options: KeyframeAnimationOptions) {
      played.push({ el: this, from: from!, to: to!, options });
    },
    getAnimations: () => [{ finished: new Promise<void>((done) => (leave = done)) }],
    showPopover: vi.fn<() => void>(),
  };
  for (const [name, stub] of Object.entries(stubs)) Object.defineProperty(proto, name, { configurable: true, writable: true, value: stub });
  const matchMedia = Object.getOwnPropertyDescriptor(window, "matchMedia");
  window.matchMedia = ((query: string) => ({
    matches: query === "(prefers-reduced-motion: reduce)" && reduced,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
  return {
    played,
    leave: () => leave(),
    restore: () => {
      for (const name of Object.keys(stubs)) delete proto[name];
      if (matchMedia) Object.defineProperty(window, "matchMedia", matchMedia);
      else delete (window as { matchMedia?: unknown }).matchMedia;
    },
  };
}
