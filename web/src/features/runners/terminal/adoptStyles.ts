/**
 * xterm.js styles its rows, theme and scrollbar through <style> elements it creates at runtime. The app's CSP
 * (default-src 'self', no 'unsafe-inline') rightly refuses inline style elements, so instead of weakening it for the
 * whole app this mirrors every <style> under root into a constructable stylesheet: CSSOM sheets are not subject to
 * the CSP's inline rule. Returns the cleanup that removes the sheets again.
 */
export function adoptInlineStyles(root: HTMLElement, doc: Document = root.ownerDocument): () => void {
  if (!("adoptedStyleSheets" in doc) || typeof CSSStyleSheet === "undefined" || !("replaceSync" in CSSStyleSheet.prototype)) {
    return () => {};
  }
  const sheets = new Map<HTMLStyleElement, { sheet: CSSStyleSheet; text: string }>();
  const mine = () => new Set([...sheets.values()].map((v) => v.sheet));
  const sync = () => {
    const before = mine();
    let changed = false;
    for (const el of root.querySelectorAll("style")) {
      const text = el.textContent ?? "";
      const known = sheets.get(el);
      if (known?.text === text) continue;
      const sheet = known?.sheet ?? new CSSStyleSheet();
      try {
        sheet.replaceSync(text);
      } catch {
        // an unparsable rule set: keep the previous one
      }
      sheets.set(el, { sheet, text });
      changed ||= !known;
    }
    for (const el of [...sheets.keys()]) {
      if (!root.contains(el)) {
        sheets.delete(el);
        changed = true;
      }
    }
    if (changed) doc.adoptedStyleSheets = [...doc.adoptedStyleSheets.filter((x) => !before.has(x)), ...mine()];
  };
  // Output rewrites the rows constantly: only mutations that touch a <style> matter.
  const isStyle = (n: Node | null | undefined) => n?.nodeName === "STYLE";
  const observer = new MutationObserver((records) => {
    const relevant = records.some(
      (r) => isStyle(r.target) || isStyle(r.target.parentNode) || [...r.addedNodes, ...r.removedNodes].some(isStyle),
    );
    if (relevant) sync();
  });
  observer.observe(root, { subtree: true, childList: true, characterData: true });
  sync();
  return () => {
    observer.disconnect();
    const owned = mine();
    doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((x) => !owned.has(x));
    sheets.clear();
  };
}
