/** The states a pointer or a keyboard brings about, drawn without either: `data-show="hover"` on an element. */
export type Shown = "hover" | "focus-visible" | "active";

const PSEUDO = /:(hover|focus-visible|active)(?![\w-])/g;
/** `:not(…)`, whose own argument may hold brackets once more. */
const NEGATED = /(:not\((?:[^()]|\([^()]*\))*\))/;

/** The selector for a drawn state: a state asked for reads `data-show`; one ruled out stays, `data-show` is ruled out too. */
const parts = (selector: string, asked: (s: string) => string) =>
  selector.split(NEGATED).map((p, i) => (i % 2 ? p.replace(PSEUDO, ':$1, [data-show~="$1"]') : asked(p))).join("");

/**
 * Repeats every rule with :hover, :focus-visible or :active for `data-show`, right after the original, so the cascade is
 * the same. It reads the rules the app really has: the gallery cannot show a state the stylesheet does not draw. Nested style
 * rules are not looked into: the sheets have none (test/stylesheets.test.ts).
 */
export function drawStates(sheets: Iterable<CSSStyleSheet> = document.styleSheets) {
  const repeat = (parent: CSSStyleSheet | CSSGroupingRule) => {
    for (let i = parent.cssRules.length - 1; i >= 0; i--) {
      const rule = parent.cssRules[i]!;
      if ("selectorText" in rule) {
        const { selectorText, style } = rule as CSSStyleRule;
        const { cssText } = style;
        const own = parts(selectorText, (s) => s);
        const shown = parts(selectorText, (s) => s.replace(PSEUDO, '[data-show~="$1"]'));
        if (shown !== own) parent.insertRule(`${shown} { ${cssText} }`, i + 1);
        // A rule for "not hovered" must let go of an element drawn as hovered.
        if (own !== selectorText) {
          parent.deleteRule(i);
          parent.insertRule(`${own} { ${cssText} }`, i);
        }
      } else if ("cssRules" in rule) repeat(rule as CSSGroupingRule);
    }
  };
  for (const sheet of sheets) repeat(sheet);
}
