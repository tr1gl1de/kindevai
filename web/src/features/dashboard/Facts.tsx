import { Children, type ReactNode } from "react";

/** Short facts on one muted line, "Coding · build-01 · 9 min": the empty ones leave no dot behind (KIN-273). */
export function Facts({ children }: { children: ReactNode }) {
  return (
    <p className="overview-facts muted tiny">
      {Children.toArray(children).map((c, n) => (
        <span key={n}>
          {n > 0 && " · "}
          {c}
        </span>
      ))}
    </p>
  );
}
