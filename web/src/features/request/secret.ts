// KIN-580: a key or a token pasted among the words: such a draft stays in memory and is never written to the device. A help,
// not a guarantee: a secret of a shape not listed here is stored like any other text.
const SHAPES =
  /-----BEGIN [A-Z ]*PRIVATE KEY-----|\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|glpat-[\w-]{20,}|npm_[A-Za-z0-9]{30,}|sk-[A-Za-z0-9_-]{20,}|[sr]k_live_[A-Za-z0-9]{16,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[\w-]{30,}|\d{6,}:[A-Za-z0-9_-]{30,}|eyJ[\w-]{10,}\.[\w-]{10,}\.[\w-]{10,}|perm[-:][\w=.-]{20,})/;
const NAMED = /(password|secret|token|aws_secret_access_key)["']?\s*[:=]\s*\S{8,}/i;

export const looksSecret = (text: string) => SHAPES.test(text) || NAMED.test(text);
