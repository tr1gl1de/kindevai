import { useId } from "react";
import { CopyButton } from "./CopyButton";

/** A shell command to run, shown as code with a copy button beside it (KIN-187); the button is described by the command. */
export function Command({
  command,
  copyLabel,
  failedHint,
  variant,
}: {
  command: string;
  copyLabel: string;
  failedHint: string;
  variant?: "primary";
}) {
  const id = useId();
  return (
    <div className="cli-command">
      <code id={id}>{command}</code>
      <CopyButton text={command} label={copyLabel} failedHint={failedHint} describedBy={id} variant={variant} />
    </div>
  );
}
