// KIN-406: the one Markdown atom for the agent's words — Claude-style formatting, nothing the text could run or fetch.
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Markdown, limitNesting, safeUrl } from "./Markdown";

describe("Markdown", () => {
  it("renders headings, lists, emphasis, inline code, code blocks, tables and links", async () => {
    const text = [
      "# Plan",
      "",
      "Adds **login** and *session* handling with `bcrypt`. ~~Old~~ gone.",
      "",
      "- first",
      "- second",
      "",
      "1. one",
      "2. two",
      "",
      "```go",
      "func main() {}",
      "```",
      "",
      "| Step | Repo |",
      "| ---- | ---- |",
      "| api  | acme/api |",
      "",
      "See [the docs](https://example.com/docs) or mail <mailto:ops@example.com>.",
    ].join("\n");
    const { container } = await renderWithI18n(<Markdown text={text} />);
    // Headings sit below the page's own: a "#" of the agent is never the page title.
    expect(screen.getByRole("heading", { name: "Plan" }).tagName).toBe("H3");
    expect(screen.getByText("login").tagName).toBe("STRONG");
    expect(screen.getByText("session").tagName).toBe("EM");
    expect(screen.getByText("bcrypt").tagName).toBe("CODE");
    expect(screen.getByText("Old").tagName).toBe("DEL");
    expect(screen.getAllByRole("list")).toHaveLength(2);
    expect(screen.getByText("func main() {}").closest("pre")).not.toBeNull();
    const table = screen.getByRole("table");
    expect(within(table).getByRole("columnheader", { name: "Step" })).toBeInTheDocument();
    expect(within(table).getByRole("cell", { name: "acme/api" })).toBeInTheDocument();
    // A wide table scrolls by itself, not the page (WCAG 1.4.10).
    expect(table.parentElement).toHaveClass("md-table");
    const link = screen.getByRole("link", { name: /the docs/ });
    expect(link).toHaveAttribute("href", "https://example.com/docs");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(screen.getByRole("link", { name: /ops@example.com/ })).toHaveAttribute("href", "mailto:ops@example.com");
    await expectAccessible(container);
  });

  it("shows raw HTML as text and never runs or loads it", async () => {
    const evil = '<script>alert(1)</script> <img src=x onerror="alert(2)"> <a href="https://evil">x</a> <b>bold</b>';
    const { container } = await renderWithI18n(<Markdown text={evil} />);
    expect(container.querySelector("script, img, iframe, b")).toBeNull();
    expect(container.querySelector("a")).toBeNull();
    expect(container).toHaveTextContent("<script>alert(1)</script>");
    expect(container.querySelector("[onerror], [href]")).toBeNull();
  });

  it("neutralises javascript:, data: and other link schemes", async () => {
    const text = [
      "[a](javascript:alert(1))",
      "[b](JaVaScRiPt:alert(1))",
      "[c](data:text/html,<script>alert(1)</script>)",
      "[d](vbscript:msgbox(1))",
      "[e](/relative/path)",
      "[f](  javascript:alert(1))",
      "<javascript:alert(1)>",
    ].join("\n\n");
    const { container } = await renderWithI18n(<Markdown text={text} />);
    expect(screen.queryAllByRole("link")).toEqual([]);
    for (const a of container.querySelectorAll("[href]")) expect(a.getAttribute("href")).toMatch(/^(https?:|mailto:)/);
    // The words stay readable.
    expect(container).toHaveTextContent("a");
    expect(container).toHaveTextContent("e");
  });

  it("shows an image's alt text and never fetches it", async () => {
    const { container } = await renderWithI18n(<Markdown text={"![a diagram](https://tracker.example/pixel.png)"} />);
    expect(container.querySelector("img")).toBeNull();
    expect(container).toHaveTextContent("a diagram");
  });

  it("keeps one-line texts inline: no paragraphs, lists or headings", async () => {
    const { container } = await renderWithI18n(<Markdown inline text={"# Add **login** `api`\n\n- item"} />);
    expect(container.querySelector("p, h1, h2, h3, h4, h5, h6, ul, ol, pre, table")).toBeNull();
    expect(container.firstElementChild?.tagName).toBe("SPAN");
    expect(screen.getByText("login").tagName).toBe("STRONG");
    expect(screen.getByText("api").tagName).toBe("CODE");
  });

  it("keeps a leading number or dash of a one-line text (review: \"1. Add X\" is a title, not a list)", async () => {
    const { container } = await renderWithI18n(
      <>
        <Markdown inline text="1. Add **X**" />
        <Markdown inline text="2) Then Y" />
        <Markdown inline text="- not a bullet" />
        <Markdown inline text="+ plus" />
      </>,
    );
    expect(container.querySelector("ol, ul")).toBeNull();
    expect(container).toHaveTextContent("1. Add X");
    expect(screen.getByText("X").tagName).toBe("STRONG");
    expect(container).toHaveTextContent("2) Then Y");
    expect(container).toHaveTextContent("- not a bullet");
    expect(container).toHaveTextContent("+ plus");
  });

  it("folds code blocks of a named language under their label", async () => {
    await renderWithI18n(<Markdown text={"Done.\n\n```json\n{\"summary\":\"x\"}\n```\n\n```sh\nmake test\n```"} fold={{ json: "Plan as JSON" }} />);
    const fold = screen.getByText("Plan as JSON").closest("details");
    expect(fold).not.toBeNull();
    expect(fold).not.toHaveAttribute("open");
    expect(within(fold as HTMLElement).getByText('{"summary":"x"}')).toBeInTheDocument();
    expect(screen.getByText("make test").closest("details")).toBeNull();
  });
});

describe("Markdown security (moved from the retired MarkdownView, KIN-410)", () => {
  it("never runs scripts or event handlers of raw HTML", async () => {
    const w = window as unknown as { pwned?: boolean };
    const { container } = await renderWithI18n(
      <Markdown text={'<script>window.pwned = true</script>\n\n<img src=x onerror="window.pwned=true">\n\n<b>bold?</b>'} />,
    );
    expect(container.querySelector("script, img, b, iframe")).toBeNull();
    expect(container.textContent).toContain("<script>window.pwned = true</script>");
    expect(w.pwned).toBeUndefined();
  });

  it("links only http(s) and mailto, opening safely; other schemes and images stay text", async () => {
    const { container } = await renderWithI18n(
      <Markdown text={"[site](https://example.com) [bad](javascript:alert(1)) [mail](mailto:a@b.c) ![pic](https://x/y.png)"} />,
    );
    const site = screen.getByRole("link", { name: "site" });
    expect(site).toHaveAttribute("href", "https://example.com");
    expect(site).toHaveAttribute("rel", "noopener noreferrer");
    expect(site).toHaveAttribute("target", "_blank");
    expect(screen.getByRole("link", { name: "mail" })).toHaveAttribute("href", "mailto:a@b.c");
    expect(screen.queryByRole("link", { name: "bad" })).toBeNull();
    expect(container.textContent).toContain("bad");
    expect(container.querySelector("img")).toBeNull();
    expect(container.textContent).toContain("pic");
  });

  it("renders a megabyte of pathological lines quickly and keeps snake_case words intact", async () => {
    const evil = [`# a${" ".repeat(200_000)}x`, `${"- ".repeat(50_000)}y`, `---${" -".repeat(100_000)}z`,
      `#${" ".repeat(9_000)}x`, `${"[".repeat(1_999)}`, `${"_a".repeat(4_000)}`, `${" ".repeat(9_000)}-x`].join("\n");
    const start = performance.now();
    await renderWithI18n(<Markdown text={`${evil}\n\nuse my_var_name here`} />);
    expect(performance.now() - start).toBeLessThan(5000);
    expect(screen.getByText(/my_var_name/)).toBeInTheDocument();
  });
});

describe("limitNesting", () => {
  it("leaves ordinary nested lists and quotes alone and flattens absurd nesting without crashing", async () => {
    const ok = "- a\n  - b\n    - c\n\n> q\n> > r";
    expect(limitNesting(ok)).toBe(ok);
    const { container } = await renderWithI18n(<Markdown text={`${"> ".repeat(50_000)}deep\n\n${"- ".repeat(50_000)}tail`} />);
    expect(container).toHaveTextContent("deep");
    expect(container).toHaveTextContent("tail");
    expect(container.querySelectorAll("ul ul ul ul ul ul ul ul ul ul").length).toBe(0);
  });
});

describe("safeUrl", () => {
  it.each([
    ["https://example.com/a?b=c", "https://example.com/a?b=c"],
    ["http://example.com", "http://example.com"],
    ["mailto:a@example.com", "mailto:a@example.com"],
    ["HTTPS://EXAMPLE.COM", "HTTPS://EXAMPLE.COM"],
    ["javascript:alert(1)", ""],
    [" javascript:alert(1)", ""],
    ["java\tscript:alert(1)", ""],
    ["data:text/html,x", ""],
    ["/relative", ""],
    ["#anchor", ""],
    ["//evil.example", ""],
    ["ftp://example.com", ""],
  ])("%s → %s", (url, want) => {
    expect(safeUrl(url)).toBe(want);
  });
});
