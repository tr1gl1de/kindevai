import { createContext, use, useEffect, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ToneIcon } from "./Badge";
import { Button } from "./Button";
import { CliText } from "./CliText";
import { Icon, type IconNode } from "./Icon";
import { Kibi, type KibiMood } from "./Kibi";
import { personHoldsFocus } from "./pageFocus";
import { Skeleton } from "./Skeleton";
import { Spinner } from "./Spinner";

/**
 * The icon of the section on screen (KIN-375). The frame of the app fills it (app/AppShell, SettingsLayout), so a page has its
 * section's icon without naming it.
 */
export const PlaceContext = createContext<IconNode | undefined>(undefined);

/**
 * Page heading that receives focus on mount, so route changes are announced and keyboard focus resets — unless
 * the person has put the focus somewhere since the page changed (KIN-595, ./pageFocus). Before it stands the icon of its
 * section, the one of the menu (KIN-375); `icon` names another, null none.
 */
export function PageHeading({ icon, children }: { icon?: IconNode | null; children: ReactNode }) {
  const here = use(PlaceContext);
  const shown = icon === undefined ? here : icon;
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (!personHoldsFocus()) ref.current?.focus();
  }, []);
  return (
    <h1 ref={ref} tabIndex={-1} className="page-heading">
      {shown && <Icon of={shown} size={24} className="place-icon" />}
      <span>{children}</span>
    </h1>
  );
}

/**
 * Waiting for data. Without a label it is a text skeleton (KIN-161; pages pass a layout-matching Skeleton where they
 * can); with a label it is a short spinner line for a process the user waits on ("Signing in…").
 */
export function Loading({ label }: { label?: string }) {
  const { t } = useTranslation();
  if (label === undefined) return <Skeleton />;
  return (
    <div className="loading" aria-busy="true">
      <Spinner />
      <span>{label || t("app.loading")}</span>
    </div>
  );
}

/** Where a page or an error sends the user back to: the list or screen one level up. */
export interface BackLink {
  to: string;
  label: string;
  /** The page's own link class (e.g. the project page's 44 px tap-link). */
  className?: string;
}

/**
 * The one error pattern for pages and sections (KIN-187): a danger-toned card with an icon, a short title, the reason,
 * and the next steps (Try again and/or a way back). The title and reason are announced once (role="alert"); the card
 * never shows Kibi (brandbook §05, KIN-120).
 */
export function ErrorState({
  message,
  title,
  onRetry,
  retrying,
  back,
}: {
  message: string;
  /** What failed, in a few words; defaults to "This could not be loaded". */
  title?: string;
  onRetry?: () => void;
  /** Said by the "Try again" button while it runs; undefined while it is not running. */
  retrying?: string;
  back?: BackLink;
}) {
  const { t } = useTranslation();
  return (
    <div className="error-state" data-tone="danger">
      <ToneIcon tone="danger" className="error-state-icon" size={24} />
      <div className="error-state-body">
        <div role="alert">
          <p className="error-state-title">{title ?? t("app.errorTitle")}</p>
          <p className="error-state-reason">
            <CliText>{message}</CliText>
          </p>
        </div>
        {(onRetry || back) && (
          <div className="error-state-actions">
            {onRetry && (
              <Button loading={retrying !== undefined} loadingText={retrying} onClick={onRetry}>{t("app.retry")}</Button>
            )}
            {back && (
              <Link className="button ghost" to={back.to}>
                {back.label}
              </Link>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

/** The back link above a detail page's heading, the same while it loads, fails or shows its data. */
export function Breadcrumb({ back }: { back: BackLink }) {
  return (
    <p className="breadcrumbs">
      <Link to={back.to} className={back.className}>
        {back.label}
      </Link>
    </p>
  );
}

/**
 * A routed page whose data failed to load (KIN-187): it keeps its back link and its heading (the entity's kind, or its
 * name when known), so the layout and the way back stay where they are, with the ErrorState card below.
 */
export function PageError({ title, back, message, onRetry }: { title: string; back?: BackLink; message: string; onRetry?: () => void }) {
  return (
    <>
      {back && <Breadcrumb back={back} />}
      <PageHeading>{title}</PageHeading>
      <ErrorState message={message} onRetry={onRetry} />
    </>
  );
}

/**
 * A detail page while it loads: its real back link and heading (the entity's kind, as on PageError), then the
 * page-shaped skeleton; without a title the skeleton draws the heading's place too.
 */
export function PageSkeleton({ back, title }: { back?: BackLink; title?: string }) {
  return (
    <>
      {back && <Breadcrumb back={back} />}
      {title === undefined ? (
        <Skeleton variant="page" />
      ) : (
        <>
          <PageHeading>{title}</PageHeading>
          <Skeleton variant="card" lines={4} />
        </>
      )}
    </>
  );
}

/**
 * A benign empty list or first use, with Kibi (KIN-120): the title says what is empty, children say why in one line,
 * action is the next step (one primary at most, KIN-162). Errors use ErrorState, which never shows the mascot.
 */
export function EmptyState({
  title,
  mood = "idle",
  level = 2,
  action,
  children,
}: {
  title: string;
  /** "none" for a small empty list inside a page section, so one page does not show Kibi several times. */
  mood?: KibiMood | "none";
  /** Heading level: 2 on a page, deeper inside a titled section. */
  level?: 2 | 3 | 4;
  action?: ReactNode;
  children?: ReactNode;
}) {
  const Heading = `h${level}` as const;
  return (
    <section className={mood === "none" ? "empty-state empty-state-inline" : "empty-state"} aria-label={title}>
      {mood !== "none" && <Kibi mood={mood} />}
      <Heading>{title}</Heading>
      {children}
      {action && <div className="empty-state-actions">{action}</div>}
    </section>
  );
}

/** Error summary for a form: announced once, lists how many fields need attention or a form-level message. */
export function FormAlert({ message }: { message?: string }) {
  if (!message) return null;
  return (
    <p role="alert" className="form-alert">
      {message}
    </p>
  );
}
