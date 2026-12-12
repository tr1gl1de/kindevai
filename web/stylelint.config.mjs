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
    "declaration-property-value-disallowed-list": [
      {
        "/^(margin|padding|gap|row-gap|column-gap)(-|$)/": [/(?<![\w.-])-?(?:\d*\.)?\d+(?:px|rem|em|ch)\b/],
        "/^border-([a-z]+-)*radius$/": [/(?<![\w.-])(?:\d*\.)?\d+(?:px|rem|em|%)/],
        "z-index": [/^-?\d/],
        "/^(transition|animation)(-|$)/": [
          /(?<![\w.-])(?:\d*\.)?\d+m?s\b/,
          /(?<![\w-])(?:ease|ease-in|ease-out|ease-in-out|cubic-bezier|steps)(?![\w-])/,
        ],
      },
      { message: (property, value) => `"${property}: ${value}": use a token of src/styles/tokens.css` },
    ],
  },
};
