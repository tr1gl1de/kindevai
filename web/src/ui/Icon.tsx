import type { ReactNode } from "react";

/** Shapes used in more than one place or by the shell; a shape of one feature is passed to Icon as children. */
const PATHS = {
  chevronDown: "m6 9 6 6 6-6",
  chevronRight: "m9 6 6 6-6 6",
  chevronUp: "m6 15 6-6 6 6",
  panel: "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM15 4v16",
  signOut: "M14 4.5h3.5a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H14M10 16.5 5.5 12 10 7.5M5.5 12H15",
  search: "m20 20-5-5a6 6 0 1 0-1 1",
  filter: "M4 6h16M7 12h10M10 18h4",
} as const;
export type IconName = keyof typeof PATHS;

/**
 * The one icon (KIN-270): a line drawing on a 24 × 24 grid in the text colour, always decorative: the control or the
 * text beside it carries the name. Sized by `size`, or by the class's CSS.
 */
export function Icon({ name, size = 20, strokeWidth = 2, className, tone, children }: {
  name?: IconName;
  size?: number;
  strokeWidth?: number;
  className?: string;
  /** For the stylesheet: the colour of a state (ui/Badge). */
  tone?: string;
  children?: ReactNode;
}) {
  return (
    <svg className={className} data-tone={tone} width={size} height={size} aria-hidden="true" focusable="false" viewBox="0 0 24 24"
      fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round">
      {name && <path d={PATHS[name]} />}
      {children}
    </svg>
  );
}
