import { Fragment } from "react";

// A command-line flag inside a sentence: "--allow-terminal", "--max-parallel-steps"; or a platform command with a
// hyphenated subcommand: "ai-platform recover-owner" (KIN-187).
const FLAG = /(--[a-z](?:[a-z0-9-]*[a-z0-9])?|\bai-platform [a-z]+(?:-[a-z]+)+)/;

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

// A run of hyphens and the character after it (if any): the line never breaks right after a hyphen of a name.
const HYPHEN = /(-+[^-]?)/u;

/**
 * A machine, repository or path name ("anna-macbook/workspaces", "atlas-mobile/atlas-app") that breaks after a "/",
 * never at its own hyphens (KIN-186): a break chance after each slash, each hyphen glued to the character after it.
 * KIN-195: a part longer than its whole line still wraps, anywhere, as a last resort (styles.css .name-text), so a
 * long hostname without a hyphen or a slash never overflows a narrow screen.
 */
export function Name({ children }: { children: string }) {
  const parts = children.split(/(?<=\/)/);
  return (
    <span className="name-text">
      {parts.map((p, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          <span className="name-part">
            {p.split(HYPHEN).map((s, j) =>
              j % 2 === 1 ? (
                <span key={j} className="name-glue">
                  {s}
                </span>
              ) : (
                <Fragment key={j}>{s}</Fragment>
              ),
            )}
          </span>
        </Fragment>
      ))}
    </span>
  );
}

// A hyphenated or slashed name inside a sentence: "win-ws-07", "anna-macbook/workspaces", "src/booking". A trailing
// dot or hyphen stays outside (end of the sentence).
const NAME = /([A-Za-z0-9_][\w.]*(?:[-/][\w.]*[A-Za-z0-9_])+)/;

/** A translated sentence with every machine, repository or path name in it set as a Name (KIN-186). */
export function NameText({ children }: { children: string }) {
  return (
    <>
      {children.split(NAME).map((part, i) =>
        i % 2 === 1 ? <Name key={i}>{part}</Name> : <Fragment key={i}>{part}</Fragment>,
      )}
    </>
  );
}
