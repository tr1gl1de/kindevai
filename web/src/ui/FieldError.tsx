import type { HTMLAttributes } from "react";
import { Icon } from "./Icon";
import { errorIcon } from "./icons";

/** What is wrong with a value (KIN-573): the words in the danger colour behind the error's icon. */
export function FieldError({ className, children, ...rest }: HTMLAttributes<HTMLParagraphElement>) {
  return (
    <p {...rest} className={className ? `field-error ${className}` : "field-error"}>
      <Icon of={errorIcon} size={16} />
      {children}
    </p>
  );
}
