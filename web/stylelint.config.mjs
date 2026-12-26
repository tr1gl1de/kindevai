// KIN-66: lint every stylesheet so a syntax error (e.g. a brace lost in a merge) fails `npm run lint`, `make lint`
// and CI. The recommended config only flags likely mistakes, not formatting.
/** @type {import("stylelint").Config} */
export default {
  extends: ["stylelint-config-recommended"],
  rules: {
    // Order-based and noisy in one feature-ordered stylesheet; it flags unrelated selectors (".secret h3:focus" vs
    // ".card-list h3") and would force reshuffling rules that parallel tasks edit.
    "no-descending-specificity": null,
    // KIN-269: spacing, radii, motion and layers are named by the tokens of src/styles/tokens.css, never by a number.
    // A value the scale cannot express needs a stylelint-disable comment that says why.
    // KIN-573: a weight is one of the roles (--weight-*), by itself: an allow-list, so that no number, keyword, calc() or
    // fallback gets past; the `font` shorthand, which carries a weight too, may only inherit.
    "declaration-property-value-allowed-list": [
      {
        "font-weight": [/^var\(--weight-[a-z]+\)$/, /^(?:inherit|initial|unset|revert|revert-layer)$/],
        font: ["inherit"],
        // KIN-672: a size and a face are the tokens' too.
        "font-size": [/^var\(--size-[a-z0-9]+\)$/, "inherit"],
        "font-family": [/^var\(--font-(?:ui|display|mono)\)$/, "inherit", '"Kindevai Consolas"'],
      },
      { message: (property, value) => `"${property}: ${value}": use a --weight-*, --size-* or --font-* role of src/styles/tokens.css` },
    ],
    "declaration-property-value-disallowed-list": [
      {
        "/^(margin|padding|gap|row-gap|column-gap)(-|$)/": [/(?<![\w.-])-?(?:\d*\.)?\d+(?:px|r?em|r?ex|r?lh|ch|[sdl]?v[whib]|vmin|vmax|pt|cm|mm)\b/i],
        "/^border-([a-z]+-)*radius$/": [/(?<![\w.-])(?:\d*\.)?\d+(?:px|rem|em|%)/i],
        "z-index": [/^(?!(?:0|-1)$)-?\d/],
        "/^(transition|animation)(-|$)/": [
          /(?<![\w.-])(?:\d*\.)?\d+m?s\b/i,
          /(?<![\w-])(?:ease|ease-in|ease-out|ease-in-out|cubic-bezier|steps|step-start|step-end|linear(?=\())(?![\w-])/,
        ],
      },
      { message: (property, value) => `"${property}: ${value}": use a token of src/styles/tokens.css` },
    ],
  },
};
