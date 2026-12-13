import type { NetworkRule } from "../../api/types";

/** "host-or-cidr ports" per line, e.g. "*.github.com 443,22". */
export function parseAllow(text: string): NetworkRule[] | undefined {
  const rules: NetworkRule[] = [];
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (!line) continue;
    const [dest, ports, extra] = line.split(/\s+/);
    if (!dest || !ports || extra) return undefined;
    const nums = ports.split(",").map((p) => Number(p));
    if (nums.some((n) => !Number.isInteger(n) || n < 1 || n > 65535)) return undefined;
    const isCidr = dest.includes("/") || /^[\d.]+$/.test(dest) || dest.includes(":");
    rules.push(isCidr ? { cidr: dest, ports: nums } : { host: dest, ports: nums });
  }
  return rules;
}

export function formatAllow(rules: NetworkRule[]): string {
  return rules.map((r) => `${r.host ?? r.cidr ?? ""} ${r.ports.join(",")}`).join("\n");
}
