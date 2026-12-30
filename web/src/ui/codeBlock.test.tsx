// KIN-483: code blocks as in an IDE agent panel — syntax colours by a lazy, bounded highlighter, the language and Copy
// over the block, long code folded with a button that opens it. The code is untrusted and always shown as written.
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Markdown } from "./Markdown";
import { MAX_HIGHLIGHT_CHARS, MAX_HIGHLIGHT_LINES, FOLD_LINES } from "./syntax";

const fence = (lang: string, code: string) => "```" + lang + "\n" + code + "\n```";
const codeOf = (c: HTMLElement) => c.querySelector("pre code") as HTMLElement;

describe("CodeBlock highlighting", () => {
  it("colours a known language with token classes and keeps the text as written", async () => {
    const code = 'func main() {\n\tfmt.Println("hi") // greet\n}';
    const { container } = await renderWithI18n(<Markdown text={fence("go", code)} />);
    await waitFor(() => expect(container.querySelector("pre code .tok-keyword")).not.toBeNull());
    expect(container.querySelector("pre code .tok-keyword")?.textContent).toBe("func");
    expect(container.querySelector("pre code .tok-string")?.textContent).toBe('"hi"');
    expect(container.querySelector("pre code .tok-comment")?.textContent).toBe("// greet");
    expect(codeOf(container).textContent).toBe(code + "\n");
    // The language is named over the block; Copy is described by it.
    expect(screen.getByText("go")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy code" })).toHaveAccessibleDescription("go");
    await expectAccessible(container);
  });

  it("understands common aliases (ts, sh, yml)", async () => {
    const { container } = await renderWithI18n(<Markdown text={[fence("ts", "const a: number = 1"), fence("sh", "echo hi"), fence("yml", "a: true")].join("\n\n")} />);
    await waitFor(() => expect(container.querySelectorAll("pre code .tok-keyword, pre code .tok-literal, pre code .tok-built_in").length).toBeGreaterThanOrEqual(3));
  });

  it("leaves an unknown language plain", async () => {
    // A known block beside it shows when the highlighter has run.
    const { container } = await renderWithI18n(<Markdown text={[fence("brainfork", "+++ --- <<< >>>"), fence("go", "func f() {}")].join("\n\n")} />);
    await waitFor(() => expect(container.querySelector("pre code .tok-keyword")).not.toBeNull());
    const odd = container.querySelectorAll("pre code")[0]!;
    expect(odd.querySelector("span")).toBeNull();
    expect(odd.textContent).toBe("+++ --- <<< >>>\n");
  });

  it("never turns code into markup: HTML in a block stays text", async () => {
    const evil = '<img src=x onerror="window.pwnedCode=true"><script>window.pwnedCode=true</script>';
    const { container } = await renderWithI18n(<Markdown text={fence("html", evil)} />);
    await waitFor(() => expect(container.querySelector("pre code .tok-tag, pre code .tok-name")).not.toBeNull());
    expect(container.querySelector("img, script")).toBeNull();
    expect(codeOf(container).textContent).toBe(evil + "\n");
    expect((window as { pwnedCode?: boolean }).pwnedCode).toBeUndefined();
  });

  it("does not highlight a block over the size or line budget, and shows it at once", async () => {
    const wide = "let x = 1;" + " ".repeat(MAX_HIGHLIGHT_CHARS);
    const tall = Array.from({ length: MAX_HIGHLIGHT_LINES + 1 }, (_, i) => `let v${i} = ${i};`).join("\n");
    const { container } = await renderWithI18n(<Markdown text={[fence("js", wide), fence("js", tall), fence("js", "let ok = 1;")].join("\n\n")} />);
    const blocks = container.querySelectorAll("pre code");
    await waitFor(() => expect(blocks[2]!.querySelector(".tok-keyword")).not.toBeNull());
    expect(blocks[0]!.querySelector("span")).toBeNull();
    expect(blocks[1]!.querySelector("span")).toBeNull();
    expect(blocks[0]!.textContent).toBe(wide + "\n");
    expect(blocks[1]!.textContent).toBe(tall + "\n");
  });

  it("keeps every character on screen while a block streams in, colouring what it has", async () => {
    const first = "const a = 1;";
    const { container, rerender, i18n } = await renderWithI18n(<Markdown streaming text={"```js\n" + first} />);
    await waitFor(() => expect(container.querySelector("pre code .tok-keyword")).not.toBeNull());
    const { I18nextProvider } = await import("react-i18next");
    const more = first + "\nconst b = 2;";
    rerender(<I18nextProvider i18n={i18n}><Markdown streaming text={"```js\n" + more} /></I18nextProvider>);
    // Right away, before the highlighter runs again: the new line is there as text, the old one keeps its colours.
    expect(codeOf(container).textContent).toBe(more + "\n");
    expect(container.querySelector("pre code .tok-keyword")).not.toBeNull();
    await waitFor(() => expect(container.querySelectorAll("pre code .tok-keyword").length).toBe(2));
  });
});

describe("CodeBlock folding", () => {
  it("folds long code under a button that names its lines, and opens it", async () => {
    const user = userEvent.setup();
    const lines = FOLD_LINES + 20;
    const code = Array.from({ length: lines }, (_, i) => `line ${i}`).join("\n");
    const { container } = await renderWithI18n(<Markdown text={fence("txt", code)} />);
    const more = screen.getByRole("button", { name: `Show all ${lines} lines` });
    expect(more).toHaveAttribute("aria-expanded", "false");
    expect(container.querySelector(".code-block")).toHaveClass("code-block-folded");
    // Folded code is still all there for search, copy and the screen reader.
    expect(codeOf(container).textContent).toBe(code + "\n");
    await user.click(more);
    expect(screen.getByRole("button", { name: "Show fewer lines" })).toHaveAttribute("aria-expanded", "true");
    expect(container.querySelector(".code-block")).not.toHaveClass("code-block-folded");
    await expectAccessible(container);
  });

  it("does not fold short code", async () => {
    await renderWithI18n(<Markdown text={fence("txt", "a\nb\nc")} />);
    expect(screen.queryByRole("button", { name: /Show all/ })).toBeNull();
  });

  it("names the fold in Russian", async () => {
    expect(FOLD_LINES).toBeLessThan(33);
    const code = Array.from({ length: 33 }, (_, i) => `l${i}`).join("\n");
    await renderWithI18n(<Markdown text={fence("txt", code)} />, "ru");
    expect(screen.getByRole("button", { name: "Показать все 33 строки" })).toBeInTheDocument();
  });
});

describe("CodeBlock fold stylesheet", () => {
  it("fades folded code out completely before the edge where the first hidden line is cut", async () => {
    const { readFileSync } = await import("node:fs");
    const css = readFileSync("src/styles/chat.css", "utf8");
    const rule = /\.code-block-folded pre \{([^}]*)\}/.exec(css)?.[1] ?? "";
    // The clear stop sits above the bottom padding (where a half line shows), not at the box's edge (100%).
    expect(rule).toMatch(/mask-image:[^;]*transparent calc\(100% - var\(--space-12\)\)\)/);
    expect(rule).toMatch(/max-height: calc\(var\(--code-fold-height\) \+ var\(--space-4\) \+ var\(--space-12\)\)/);
  });
});
