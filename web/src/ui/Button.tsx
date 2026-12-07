import type { ButtonHTMLAttributes, ReactNode, Ref } from "react";

/**
 * Brand System v1.0 (KIN-156): one Honey primary per view or section; secondary is the default; ghost for quiet row
 * actions; danger is an outline (a filled danger button is only the confirming button of a ConfirmDialog).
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
  ref?: Ref<HTMLButtonElement>;
};

export function Button({ variant, size, type = "button", loading, loadingText, icon, className, disabled, children, ...rest }: Props) {
  return (
    <button
      type={type}
      className={buttonClass(variant, size, className)}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      {...rest}
    >
      {loading ? (
        <span className="spinner button-spinner" aria-hidden="true" />
      ) : (
        icon && (
          <span className="button-icon" aria-hidden="true">
            {icon}
          </span>
        )
      )}
      {loading && loadingText ? loadingText : children}
    </button>
  );
}

/** An icon-only button: the label is its accessible name (and the tooltip of a pointer user). */
export function IconButton({
  label,
  icon,
  variant = "ghost",
  size,
  className,
  ...rest
}: Omit<Props, "children" | "loading" | "loadingText" | "icon"> & { label: string; icon: ReactNode }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={buttonClass(variant, size, ["icon-button", className].filter(Boolean).join(" "))}
      {...rest}
    >
      <span className="button-icon" aria-hidden="true">
        {icon}
      </span>
    </button>
  );
}
