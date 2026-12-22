import { useId, type ReactNode } from "react";

type Level = 2 | 3;
const Heading = ({ level, id, children }: { level: Level; id: string; children: ReactNode }) =>
  level === 2 ? <h2 id={id}>{children}</h2> : <h3 id={id}>{children}</h3>;

/**
 * A surface for one topic (KIN-156): header (title and quiet actions), body, and a footer for its actions. With a
 * title it is a region named by it; "warn" paints the warning surface for something that needs attention.
 */
export function Card({
  title,
  headingLevel = 2,
  actions,
  footer,
  tone,
  flat,
  className,
  id: anchor,
  children,
}: {
  title?: ReactNode;
  headingLevel?: Level;
  actions?: ReactNode;
  footer?: ReactNode;
  tone?: "warn";
  /** Where the page's blocks are sections (KIN-486): no frame, the title over the section's line. */
  flat?: boolean;
  className?: string;
  /** Element id, for in-page links and focus moves (KIN-162). */
  id?: string;
  children?: ReactNode;
}) {
  const id = useId();
  const classes = ["card", tone, flat && "flat", className].filter(Boolean).join(" ");
  const body = (
    <>
      {(title || actions) && (
        <div className="card-header">
          {title && (
            <Heading level={headingLevel} id={id}>
              {title}
            </Heading>
          )}
          {actions && <div className="card-actions">{actions}</div>}
        </div>
      )}
      <div className="card-body">{children}</div>
      {footer && <div className="card-footer">{footer}</div>}
    </>
  );
  return title ? (
    <section className={classes} aria-labelledby={id} id={anchor}>
      {body}
    </section>
  ) : (
    <div className={classes} id={anchor}>
      {body}
    </div>
  );
}

/** A titled part of a page: heading with optional actions on its right, a short description, then the content. */
export function Section({
  title,
  description,
  actions,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  className?: string;
  children?: ReactNode;
}) {
  const id = useId();
  return (
    <section className={["page-section", className].filter(Boolean).join(" ")} aria-labelledby={id}>
      <div className="section-head">
        <h2 id={id}>{title}</h2>
        {actions && <div className="card-actions">{actions}</div>}
      </div>
      {description && <p className="muted">{description}</p>}
      {children}
    </section>
  );
}
