import type { ReactNode } from "react";
import { Icon, type IconNode } from "./Icon";

/**
 * A short thing named in a row of its kind: a path, a tool (KIN-406). Not a control and not a state: a state is a Badge,
 * a label people give is a Tag. `code`: the name is code (a path, a command) and is set in the mono face. `icon`: a sign
 * of its kind or state beside the words, never instead of them.
 */
export function Chip({ code, icon, children }: { code?: boolean; icon?: IconNode; children: ReactNode }) {
  return (
    <span className="chip">
      {icon && <Icon of={icon} size={14} className="chip-icon" />}
      {code ? <code>{children}</code> : children}
    </span>
  );
}
