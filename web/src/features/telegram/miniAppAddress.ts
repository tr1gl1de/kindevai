/**
 * The Mini App address for @BotFather: the --public-url origin, never the address this browser happens to use
 * (KIN-162). Telegram opens Mini Apps only over HTTPS, so without an HTTPS public URL there is none.
 */
export function miniAppAddress(publicUrl: string): string | null {
  if (!publicUrl) return null;
  try {
    const u = new URL(publicUrl);
    return u.protocol === "https:" ? `${u.origin}/` : null;
  } catch {
    return null;
  }
}
