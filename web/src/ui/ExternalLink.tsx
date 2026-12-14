import type { AnchorHTMLAttributes } from "react";
import { Icon } from "./Icon";

/** A link to another site: a new tab that cannot reach back to this one, with the arrow that says so. */
export function ExternalLink({ children, ...rest }: Omit<AnchorHTMLAttributes<HTMLAnchorElement>, "target" | "rel"> & { href: string }) {
  return (
    <a {...rest} target="_blank" rel="noopener noreferrer">
      {children}
      <Icon className="external-icon" size={14}>
        <path d="M8 16 17 7M9 7h8v8" />
      </Icon>
    </a>
  );
}
