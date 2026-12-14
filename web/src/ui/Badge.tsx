import type { HTMLAttributes, ReactNode } from "react";
import { Icon, type IconNode, type IconSize } from "./Icon";
import { errorIcon, infoIcon, successIcon, warningIcon } from "./icons";

/** Visual tone of a state (Brand System components.md): neutral, info, success, warning or danger. */
export type Tone = "neutral" | "info" | "success" | "warning" | "danger";

const ICONS: Record<Exclude<Tone, "neutral">, IconNode> = { info: infoIcon, success: successIcon, warning: warningIcon, danger: errorIcon };

/** The decorative icon of a tone (badges, the error card of KIN-187); the text next to it carries the meaning. */
export function ToneIcon({ tone, className, size = 20 }: { tone: Exclude<Tone, "neutral">; className: string; size?: IconSize }) {
  return <Icon of={ICONS[tone]} className={className} tone={tone} size={size} />;
}

/**
 * A state label: always text; a non-neutral tone adds a decorative icon and a colour, so the state never rests on
 * colour alone (KIN-120). `className` keeps a feature's own emphasis classes. `accent`: the brand's fill, for the one
 * thing that is true of the whole page (the demo data). `icon`: a state with a sign of its own keeps it everywhere (KIN-374).
 */
export function Badge({ tone = "neutral", icon, accent, className, children, ...rest }: Omit<HTMLAttributes<HTMLSpanElement>, "children" | "className"> & { tone?: Tone; icon?: IconNode; accent?: boolean; className?: string; children: ReactNode }) {
  return (
    <span className={`badge tone-${tone}${accent ? " badge-accent" : ""}${className ? ` ${className}` : ""}`} {...rest}>
      {icon ? <Icon of={icon} tone={tone} className="badge-icon" size={14} /> : tone !== "neutral" && <ToneIcon tone={tone} className="badge-icon" size={14} />}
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
