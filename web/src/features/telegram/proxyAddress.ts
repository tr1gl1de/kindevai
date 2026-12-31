/** The validation codes of the proxy fields (internal/identity/domain/telegram_connection.go); each has a text in the catalogue. */
const codes = [
  "proxy_url_required",
  "proxy_url_format",
  "proxy_scheme",
  "proxy_url_credentials",
  "proxy_url_path",
  "proxy_url_query",
  "proxy_host",
  "proxy_port",
  "proxy_username_required",
  "proxy_username_format",
  "proxy_password_format",
] as const;
export type ProxyErrorCode = (typeof codes)[number];

/** A server validation code as one this build has a text for, or undefined. */
export const proxyErrorCode = (code: string | undefined): ProxyErrorCode | undefined => codes.find((c) => c === code);

const schemes = ["http", "https", "socks5"];

/**
 * What is wrong with a proxy address "<scheme>://<host>:<port>" before it is sent, as the server's code; undefined when
 * it may be sent. An empty address means "no proxy", which a typed login or password contradicts. The server checks
 * again and is stricter about the host.
 */
export function proxyAddressError(address: string, credentialsTyped: boolean): ProxyErrorCode | undefined {
  if (address === "") return credentialsTyped ? "proxy_url_required" : undefined;
  const m = /^([a-z][a-z0-9+.-]*):\/\/(.*)$/i.exec(address);
  if (!m || /\s/.test(address)) return "proxy_url_format";
  if (!schemes.includes(m[1]!.toLowerCase())) return "proxy_scheme";
  const rest = m[2]!.replace(/\/$/, "");
  if (rest.includes("@")) return "proxy_url_credentials";
  if (/[?#]/.test(rest)) return "proxy_url_query";
  if (rest.includes("/")) return "proxy_url_path";
  const hp = /^(\[[0-9a-f:.]+\]|[^:[\]]*)(?::(.*))?$/i.exec(rest);
  if (!hp || hp[1] === "") return "proxy_host";
  const port = hp[2] ?? "";
  if (!/^\d{1,5}$/.test(port) || Number(port) < 1 || Number(port) > 65535) return "proxy_port";
  return undefined;
}
