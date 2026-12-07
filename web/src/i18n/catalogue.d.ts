// KIN-174: the halves of a catalogue that tooling/catalogueSplit.ts builds from src/i18n/locales/<lng>.ts.
declare module "*.ts?core" {
  const strings: Record<string, unknown>;
  export default strings;
}
declare module "*.ts?rest" {
  const strings: Record<string, unknown>;
  export default strings;
}
