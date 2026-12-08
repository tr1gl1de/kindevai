/* eslint-disable no-underscore-dangle -- xterm's private internals: it has no public way to style cells (KIN-205) */
/** What a row factory looks like from here: the one method that styles a cell inline. */
interface RowFactoryProto {
  _addStyle?: (el: HTMLElement, style: string) => void;
}

const PATCHED = Symbol.for("kindevai.cellStylesThroughCssom");

/**
 * Lets xterm.js colour truecolor cells under the app's CSP (KIN-205). xterm 6's DOM renderer gives a cell with a
 * 24-bit foreground/background (or a minimum-contrast override) its colour with setAttribute("style", …) in
 * DomRendererRowFactory._addStyle — its only style attribute write. The CSP (no 'unsafe-inline') refuses style
 * attributes, so the colour was lost and the browser logged an error per cell. The same declarations written
 * through the CSSOM (`style.cssText`) are not governed by the CSP, so the policy stays strict for the whole app.
 *
 * xterm has no public option for this: the row factory is reached through its internals (Terminal._core →
 * render service → DOM renderer → row factory) and patched on its class, so a renderer xterm creates later is
 * covered too. Returns false and changes nothing when those internals are not there (another xterm version); the
 * visual suite's terminal check (web/e2e/terminal.e2e.ts) fails then.
 */
export function styleCellsThroughCssom(term: unknown): boolean {
  const core = (term as { _core?: { _renderService?: { _renderer?: { value?: { _rowFactory?: object } } } } } | null)
    ?._core;
  const factory = core?._renderService?._renderer?.value?._rowFactory;
  if (!factory) return false;
  const proto = Object.getPrototypeOf(factory) as RowFactoryProto & { [PATCHED]?: true };
  if (proto[PATCHED]) return true;
  if (typeof proto._addStyle !== "function") return false;
  proto._addStyle = (el: HTMLElement, style: string) => {
    el.style.cssText += `${style};`;
  };
  proto[PATCHED] = true;
  return true;
}
