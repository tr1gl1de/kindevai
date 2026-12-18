import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { CopyButton } from "./CopyButton";
import { FOLD_LINES, canHighlight, highlight, nextHighlightDelay } from "./syntax";

type Node = { type: string; value?: string; tagName?: string; properties?: { className?: unknown }; children?: Node[] };

/** The highlighter's tree as spans: only its class names and text are used, so nothing in the code becomes markup. */
function draw(nodes: Node[] | undefined): ReactNode[] {
  return (nodes ?? []).map((n, i) => {
    if (n.type === "text") return n.value ?? "";
    if (n.type !== "element") return null;
    const cls = n.properties?.className;
    // The grammar's kinds ("keyword", "title function_"), each as a class of the stylesheet's.
    const className = Array.isArray(cls) ? cls.map((c) => `tok-${String(c)}`).join(" ") : undefined;
    return <span key={i} className={className}>{draw(n.children)}</span>;
  });
}

/**
 * The code coloured by the lazy highlighter (ui/syntax). While the block streams in, the part coloured last time stays
 * coloured and what came after it is plain text until the next pass: colour only, so nothing moves.
 */
function useHighlighted(code: string, language: string | undefined): ReactNode {
  const [done, setDone] = useState<{ code: string; language?: string; tree: ReactNode[] }>();
  const last = useRef({ start: -Infinity, ms: 0 });
  const wanted = canHighlight(code, language);
  useEffect(() => {
    if (!wanted) return;
    let alive = true;
    const wait = nextHighlightDelay(performance.now() - last.current.start, last.current.ms);
    const timer = window.setTimeout(() => {
      const start = performance.now();
      last.current = { start, ms: 0 };
      void highlight(code, language).then((root) => {
        // The time of the pass (the first one includes loading the chunks): the next pass waits four times as long.
        last.current = { start, ms: performance.now() - start };
        if (alive && root) setDone({ code, language, tree: draw(root.children as Node[]) });
      });
    }, wait);
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
  }, [code, language, wanted]);
  if (!wanted || !done || done.language !== language) return code;
  if (done.code === code) return done.tree;
  return code.startsWith(done.code) ? (
    <>
      <Fragment>{done.tree}</Fragment>
      {code.slice(done.code.length)}
    </>
  ) : (
    code
  );
}

const lineCount = (code: string) => {
  let n = 1;
  for (let i = code.indexOf("\n"); i >= 0; i = code.indexOf("\n", i + 1)) n++;
  return n;
};

/**
 * A block of code in the agent's words (KIN-429, KIN-483): the language over it and a button that copies it, the code
 * in syntax colours, and code over FOLD_LINES folded under a button that opens it, as in an IDE's agent panel. The
 * Copy button is described by the language, so several "Copy code" buttons of one answer tell apart (KIN-187).
 * `code` is the plain text: it is drawn and copied as written.
 */
export function CodeBlock({ language, code }: { language?: string; code: string }) {
  const { t } = useTranslation();
  const id = useId();
  const [open, setOpen] = useState(false);
  const lines = lineCount(code);
  const folds = lines > FOLD_LINES;
  const folded = folds && !open;
  const drawn = useHighlighted(code, language);
  return (
    <div className={folded ? "code-block code-block-folded" : "code-block"}>
      <div className="code-block-head">
        <span id={id} className="code-block-language">{language || t("chat.code")}</span>
        <CopyButton text={code} size="sm" variant="ghost" label={t("chat.copyCode")} failedHint={t("chat.copyFailed")} describedBy={id} />
      </div>
      {/* A long line scrolls inside the block; the keyboard can scroll it too (WCAG 2.1.1). */}
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a region that scrolls must take the keyboard (axe scrollable-region-focusable) */}
      <pre tabIndex={0} id={`${id}-code`}>
        <code className={language ? `language-${language}` : undefined}>
          {drawn}
          {"\n"}
        </code>
      </pre>
      {folds && (
        <div className="code-block-foot">
          <Button variant="ghost" size="sm" aria-expanded={open} aria-controls={`${id}-code`} onClick={() => setOpen(!open)}>
            {open ? t("chat.codeShowFewer") : t("chat.codeShowAll", { count: lines })}
          </Button>
        </div>
      )}
    </div>
  );
}
