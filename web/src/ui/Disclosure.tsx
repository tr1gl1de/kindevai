import { useState, type ReactNode } from "react";
import { Icon } from "./Icon";
import { closedIcon } from "./icons";

/**
 * A thing that opens (KIN-585), on the browser's `<details>`: it brings the role and the state for a screen reader, the
 * keyboard, find-in-page and links to what is inside. Its row is one target: a chevron that turns, the title, and on the
 * right a short summary of what is inside, where the screen already has it.
 *
 * `inline` is a quiet line under a sentence or a form; `section` is a part of a page (neighbours share one surface,
 * with a rule between them); `technical` is what a program said, for whoever looks into it.
 *
 * It keeps itself open through new data. `reveal` opens it when something inside must be seen (an error in a field, a
 * link to it) and never shuts it; `open` with `onOpenChange` leaves the choice to the screen.
 */
export function Disclosure({ title, meta, variant = "inline", open, defaultOpen = false, reveal = false, onOpenChange, id, titleId, className, children }: {
  title: ReactNode;
  /** A count, a name or a badge: what one learns without opening. */
  meta?: ReactNode;
  variant?: "inline" | "section" | "technical";
  open?: boolean;
  defaultOpen?: boolean;
  reveal?: boolean;
  onOpenChange?: (open: boolean) => void;
  id?: string;
  titleId?: string;
  className?: string;
  children: ReactNode;
}) {
  const [own, setOwn] = useState(defaultOpen || reveal);
  const [revealed, setRevealed] = useState(reveal);
  if (reveal !== revealed) {
    setRevealed(reveal);
    if (reveal) setOwn(true);
  }
  const shown = open ?? own;
  return (
    <details id={id} className={["disclosure", `disclosure-${variant}`, className].filter(Boolean).join(" ")} open={shown}
      onToggle={(e) => {
        // React lets a nested one's `toggle` reach here.
        if (e.target !== e.currentTarget) return;
        const now = e.currentTarget.open;
        if (now === shown) return;
        setOwn(now);
        onOpenChange?.(now);
      }}>
      <summary>
        <Icon of={closedIcon} size={16} className="disclosure-chevron" />
        <span className="disclosure-head">
          <span className="disclosure-title" id={titleId}>{title}</span>
          {meta !== undefined && meta !== null && meta !== false && <span className="disclosure-meta">{meta}</span>}
        </span>
      </summary>
      <div className="disclosure-body">{children}</div>
    </details>
  );
}
