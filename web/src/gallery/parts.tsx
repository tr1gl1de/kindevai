import type { ReactNode } from "react";
import { Card } from "../ui/Card";
import { Icon } from "../ui/Icon";

/** Does nothing: a state is shown, not changed. */
export const nothing = () => {};

/** The states a pointer or a keyboard brings about, with the name of each in strings.ts (states.ts draws them). */
export const SHOWN = [["rest", undefined], ["hover", "hover"], ["focus", "focus-visible"], ["active", "active"]] as const;

export const Refresh = () => (
  <Icon>
    <path d="M20 6v5h-5M4 18v-5h5M6.5 9a6.5 6.5 0 0 1 11-2.5L20 11M4 13l2.5 4.500a6.5 6.5 0 0 0 11-2.500" />
  </Icon>
);

/** One component: its name in the code and its states. */
export const Part = ({ name, children }: { name: string; children: ReactNode }) => (
  <Card title={name} headingLevel={3}>
    <div className="gallery-specimens">{children}</div>
  </Card>
);

export const Specimen = ({ label, wide, children }: { label: string; wide?: boolean; children: ReactNode }) => (
  <figure className={wide ? "gallery-specimen gallery-wide" : "gallery-specimen"}>
    {children}
    <figcaption>{label}</figcaption>
  </figure>
);

export const Group = ({ title, children }: { title: string; children: ReactNode }) => (
  <section className="gallery-group">
    <h2>{title}</h2>
    <div className="gallery-atoms">{children}</div>
  </section>
);
