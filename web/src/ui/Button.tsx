import type { ButtonHTMLAttributes, ReactNode, Ref } from "react";
import { Icon } from "./Icon";
import { doneIcon } from "./icons";
import { Spinner } from "./Spinner";

/**
 * Brand System v1.0 (KIN-156, KIN-567): one Honey primary per page or dialog; secondary, a tonal pill, is the default; ghost,
 * a coloured word, for quiet row actions; danger is an outline (a filled danger button is only the confirming button of a ConfirmDialog).
 */
export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";
export type ButtonSize = "sm" | "md";

/** The classes of a button, also for a router Link that looks like one. */
export function buttonClass(variant: ButtonVariant = "secondary", size: ButtonSize = "md", extra?: string): string {
  return ["button", variant === "secondary" ? null : variant, size === "sm" ? "button-sm" : null, extra]
    .filter(Boolean)
    .join(" ");
}

type Props = Omit<ButtonHTMLAttributes<HTMLButtonElement>, "type"> & {
  variant?: ButtonVariant;
  size?: ButtonSize;
  type?: "button" | "submit" | "reset";
  /** Busy: disabled, with a spinner and the progress text in place of the label. */
  loading?: boolean;
  loadingText?: string;
  /** Decorative icon before the label; the label names the button. */
  icon?: ReactNode;
  /** The action has just succeeded: a tick takes the icon's place for a moment. Only with `icon`, so nothing moves. */
  done?: boolean;
  ref?: Ref<HTMLButtonElement>;
};

export function Button({ variant, size, type = "button", loading, loadingText, icon, done, className, disabled, children, ...rest }: Props) {
  return (
    <button
      type={type}
      className={buttonClass(variant, size, className)}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      {...rest}
    >
      {loading ? (
        <Spinner size="sm" />
      ) : (
        icon && (
          <span className="button-icon" aria-hidden="true">
            {done ? <Icon of={doneIcon} className="button-done" /> : (
              icon
            )}
          </span>
        )
      )}
      {loading && loadingText ? loadingText : children}
    </button>
  );
}

/**
 * A press target that draws itself: a tab, a row of a menu, the whole of a file's card. Only the browser's own look is
 * taken off; the look comes with `className`. For a button that looks like one, use Button.
 */
export const BareButton = ({ type = "button", className, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { className: string; ref?: Ref<HTMLButtonElement> }) => (
  <button type={type} className={`bare-button ${className}`} {...rest} />
);

/** An icon-only button: the label is its accessible name (and the tooltip of a pointer user). */
export const IconButton = ({ label, variant = "ghost", className, ...rest }: Omit<Props, "children" | "loadingText"> & { label: string; icon: ReactNode }) => (
  <Button aria-label={label} title={label} variant={variant} className={["icon-button", className].filter(Boolean).join(" ")} {...rest} />
);
