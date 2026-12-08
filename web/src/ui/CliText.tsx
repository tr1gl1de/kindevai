import { Fragment } from "react";

// A command-line flag inside a sentence: "--allow-terminal", "--max-parallel-steps"; or a Kindevai binary with its
// hyphenated subcommand, if any: "ai-platform recover-owner", "ai-runner" (KIN-187).
const FLAG = /(--[a-z](?:[a-z0-9-]*[a-z0-9])?|\bai-(?:platform|runner)(?: [a-z]+(?:-[a-z]+)+)?)/;

/**
 * A translated sentence with every CLI flag in it set as code that never breaks at its own hyphens (KIN-181): the line
 * wraps between words and flags only, so "--allow-terminal" never reads "--allow-" / "terminal" at the edge.
 */
export function CliText({ children }: { children: string }) {
  return (
    <>
      {children.split(FLAG).map((part, i) =>
        i % 2 === 1 ? (
          <code key={i} className="cli-flag">
            {part}
          </code>
        ) : (
          <Fragment key={i}>{part}</Fragment>
        ),
      )}
    </>
  );
}
