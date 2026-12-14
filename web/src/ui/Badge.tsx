import type { HTMLAttributes, ReactNode } from "react";
import { Icon } from "./Icon";

/** Visual tone of a state (Brand System components.md): neutral, info, success, warning or danger. */
export type Tone = "neutral" | "info" | "success" | "warning" | "danger";

const ICONS: Record<Exclude<Tone, "neutral">, ReactNode> = {
  info: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 11v5M12 8h.01" />
    </>
  ),
  success: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="m8 12 3 3 5-6" />
    </>
  ),
  warning: <path d="M12 4 21 20H3ZM12 10v4M12 17h.01" />,
  danger: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="m9 9 6 6M15 9l-6 6" />
    </>
  ),
};

/** The decorative icon of a tone (badges, the error card of KIN-187); the text next to it carries the meaning. */
export function ToneIcon({ tone, className }: { tone: Exclude<Tone, "neutral">; className: string }) {
  return (
    <Icon className={className} tone={tone} strokeWidth={2.25}>
      {ICONS[tone]}
    </Icon>
  );
}

/**
 * A state label: always text; a non-neutral tone adds a decorative icon and a colour, so the state never rests on
 * colour alone (KIN-120). `className` keeps a feature's own emphasis classes. `accent`: the brand's fill, for the one
 * thing that is true of the whole page (the demo data).
 */
export function Badge({ tone = "neutral", accent, className, children, ...rest }: Omit<HTMLAttributes<HTMLSpanElement>, "children" | "className"> & { tone?: Tone; accent?: boolean; className?: string; children: ReactNode }) {
  return (
    <span className={`badge tone-${tone}${accent ? " badge-accent" : ""}${className ? ` ${className}` : ""}`} {...rest}>
      {tone !== "neutral" && <ToneIcon tone={tone} className="badge-icon" />}
      {children}
    </span>
  );
}

/** Severity/fill levels shared by alerts and storage: info, ok, warning/high (attention) and critical. */
export type Level = "info" | "ok" | "warning" | "high" | "critical";
const LEVEL_TONE: Record<Level, Tone> = { info: "info", ok: "success", warning: "warning", high: "warning", critical: "danger" };

/** A level badge; `level-warning`/`level-high` add the warning surface, `level-critical` the danger fill. */
export function LevelBadge({ level, children }: { level: Level; children: ReactNode }) {
  return (
    <Badge tone={LEVEL_TONE[level]} className={`level-badge level-${level}`}>
      {children}
    </Badge>
  );
}
