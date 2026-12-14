/** The states a pointer or a keyboard brings about, drawn without either: `data-show="hover"` on an element. */
export type Shown = "hover" | "focus-visible" | "active";

const PSEUDO = /:(hover|focus-visible|active)(?![\w-])/g;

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
        const shown = selectorText.replace(PSEUDO, '[data-show~="$1"]');
        if (shown !== selectorText) parent.insertRule(`${shown} { ${style.cssText} }`, i + 1);
      } else if ("cssRules" in rule) repeat(rule as CSSGroupingRule);
    }
  };
  for (const sheet of sheets) repeat(sheet);
}
