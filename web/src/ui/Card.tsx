import { useId, type ReactNode } from "react";
import { Icon } from "./Icon";
import { closedIcon } from "./icons";
import { useKeptOpen } from "./useKeptOpen";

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

/** How a block of a page folds (KIN-643). */
export interface SectionFold {
  /** What one learns without opening: a count, a figure, a state badge. */
  summary?: ReactNode;
  /** For what must be seen (a failure, something waiting): opens the block, and never shuts it again by itself. */
  defaultOpen?: boolean;
  /** Something is wrong: it is opened even where the person had shut it, and their choice stays remembered. */
  problem?: boolean;
  /** The name the person's choice is remembered under in this browser; without it the choice lasts for this view. */
  rememberAs?: string;
}

/**
 * A titled part of a page: heading with optional actions on its right, a short description, then the content.
 * `block` gives it a surface of its own. With `fold` (KIN-643) the heading is a disclosure button (APG accordion): the
 * body is `hidden` while shut; the summary stands beside the title of a shut one, the actions come with the body. Folded blocks
 * are stacked on one surface by a `section-stack` around them.
 */
export function Section({
  title,
  description,
  actions,
  block,
  fold,
  className,
  children,
}: {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  block?: boolean;
  fold?: SectionFold;
  className?: string;
  children?: ReactNode;
}) {
  const id = useId();
  const [kept, toggle] = useKeptOpen(fold?.rememberAs, fold?.defaultOpen ?? false, fold?.problem ?? false);
  const open = !fold || kept;
  const summary = fold?.summary;
  // What the open body shows is not said twice, and a summary that changes there moves nothing under the reader.
  const summarised = !open && summary !== undefined && summary !== null && summary !== false;
  const body = (
    <>
      {description && <p className="muted">{description}</p>}
      {children}
    </>
  );
  return (
    <section className={["page-section", block && "section-block", fold && "section-fold", className].filter(Boolean).join(" ")} aria-labelledby={id}>
      <div className="section-head">
        {fold ? (
          <h2>
            <button type="button" className="section-toggle" aria-expanded={open} aria-controls={`${id}-body`}
              aria-describedby={summarised ? `${id}-summary` : undefined} onClick={toggle}>
              <Icon of={closedIcon} size={16} className="section-chevron" />
              <span id={id}>{title}</span>
            </button>
          </h2>
        ) : (
          <h2 id={id}>{title}</h2>
        )}
        {summarised && <span className="section-summary" id={`${id}-summary`}>{summary}</span>}
        {actions && open && <div className="card-actions">{actions}</div>}
      </div>
      {fold ? <div className="section-body" id={`${id}-body`} hidden={!open}>{body}</div> : body}
    </section>
  );
}
