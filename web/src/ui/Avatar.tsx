import type { ReactNode } from "react";

/** Two letters of a name: the first letters of its first two words, else its first two letters. */
export function initials(name: string): string {
  const [first = [], second] = name.split(/[^\p{L}\p{N}]+/u).filter(Boolean).map((w) => Array.from(w));
  return (second ? [first[0], second[0]] : first.slice(0, 2)).join("").toUpperCase() || Array.from(name)[0] || "?";
}

/** Who it is, as two letters in a circle. Decorative: the name beside it, visible or not, says who. */
export function Avatar({ name, size, accent, children }: {
  name: string;
  size?: "sm" | "lg";
  /** The brand's fill, for an agent among people. */
  accent?: boolean;
  /** A drawing in place of the letters. */
  children?: ReactNode;
}) {
  return (
    <span className={["avatar", size && `avatar-${size}`, accent && "avatar-accent"].filter(Boolean).join(" ")} aria-hidden="true">
      {children || initials(name)}
    </span>
  );
}
