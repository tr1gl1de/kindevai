// KIN-406: the one Markdown atom for the agent's words — Claude-style formatting, nothing the text could run or fetch.
import { act, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { stubContainerWidth } from "../test/viewport";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Markdown, safeUrl } from "./Markdown";
import { MemoryRouter } from "react-router";
import { boundMarkdown, holdUnfinished } from "./markdownLimits";
import { MAX_ISSUE_LINKS } from "./markdownRefs";
import { cpuCost } from "../test/cpuCost";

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
    // Rendered once: a second copy in the document would make the text ambiguous below. 60 units is about 5 s.
    const cost = await cpuCost(() => renderWithI18n(<Markdown text={`${evil}\n\nuse my_var_name here`} />), 60, 1);
    expect(cost).toBeLessThan(60);
    expect(screen.getByText(/my_var_name/)).toBeInTheDocument();
  });
});

/**
 * What a render costs, in units of CPU time (test/cpuCost, KIN-625): the load of the machine does not count. Each render
 * is unmounted, so the runs do not pile up in the document.
 */
const renderCost = (text: string, limit: number, runs?: number) =>
  cpuCost(async () => (await renderWithI18n(<Markdown text={text} />)).container.remove(), limit, runs);

describe("boundMarkdown", () => {
  it("leaves ordinary nested lists, quotes and fenced code alone", () => {
    const ok = "- a\n  - b\n    - c\n\n> q\n> > r";
    expect(boundMarkdown(ok)).toBe(ok);
    const code = "```sh\n" + " ".repeat(100) + "x\n- - - - - - - - - - - - y\n>>>>>>>>>>>>>>>>>> z\n```";
    expect(boundMarkdown(code)).toBe(code);
    const tilde = "~~~\n" + "- ".repeat(40) + "y\n~~~\n- - - - - - - - - - - - y";
    expect(boundMarkdown(tilde)!.split("\n")[1]).toBe("- ".repeat(40) + "y");
    expect(boundMarkdown(tilde)!.split("\n")[3]).not.toBe("- - - - - - - - - - - - y");
  });

  it("counts a quote marker without a following space and tab-separated markers", async () => {
    for (const text of [">".repeat(5000) + "x", ">".repeat(50_000) + "x", "-\t>".repeat(20_000) + "x", "1. ".repeat(50_000) + "y"]) {
      expect(await renderCost(text, 35)).toBeLessThan(35); // about 3 s
      const { container } = await renderWithI18n(<Markdown text={text} />);
      expect(container).toHaveTextContent(/[xy]/);
      container.remove();
    }
  });

  it("scans markers in linear time (no overlapping whitespace backtracking)", async () => {
    const scan = () => {
      boundMarkdown(Array(8).fill("-" + " ".repeat(30)).join("") + "x");
      boundMarkdown(Array(8).fill("-" + " ".repeat(40)).join("") + "\u0001");
    };
    // Microseconds when linear; backtracking over this input took seconds. 6 units is about 500 ms.
    expect(await cpuCost(scan, 6)).toBeLessThan(6);
  });

  it("keeps fenced code as written, and copies the original", async () => {
    const code = " ".repeat(100) + "wide\n- - - - - - - - - - - - y";
    const { container } = await renderWithI18n(<Markdown text={"```\n" + code + "\n```"} />);
    expect(container.querySelector("pre code")?.textContent).toBe(code + "\n");
  });
});

describe("Markdown budgets", () => {
  it("shows a very long line as plain text and keeps the rest formatted", async () => {
    const line = "*a".repeat(5000);
    const { container } = await renderWithI18n(<Markdown text={`**bold**\n\n${line}`} />);
    expect(container.querySelector("strong")?.textContent).toBe("bold");
    expect(container.textContent).toContain(line);
    expect(container.querySelectorAll("em").length).toBe(0);
  });

  it("shows a text over the size budget as plain text in a block", async () => {
    const big = `# Title\n\n${"word ".repeat(30_000)}`;
    const { container } = await renderWithI18n(<Markdown text={big} />);
    expect(container.querySelector("h3")).toBeNull();
    expect(container.querySelector("pre.md-plain")?.textContent).toBe(big);
  });

  it("stays fast when inline constructs pile up, and the cost grows no faster than the input", async () => {
    const cases: Record<string, (n: number) => string> = {
      links: (n) => "[a".repeat(n) + "](x)".repeat(n),
      emphasis: (n) => "*_".repeat(n) + "a",
      stars: (n) => "*a".repeat(n),
      backticks: (n) => Array.from({ length: n }, (_, i) => "`".repeat(i % 40 + 1)).join(" "),
    };
    // The guard is the growth: the input grows 25 times, so quadratic parsing would take ~625 times longer (minutes, as
    // before KIN-410), linear at most ~25. Both sides are the best of several runs of CPU time; the floor (30 units, about
    // 2.5 s) only covers the start-up cost of a tiny render, and the ceiling (95 units) stays far below a quadratic parse.
    for (const make of Object.values(cases)) {
      const small = await renderCost(make(2000), 0, 3);
      const limit = Math.min(95, Math.max(30, small * 40));
      expect(await renderCost(make(50_000), limit, 3)).toBeLessThan(limit);
    }
  });
});

describe("Markdown line breaks", () => {
  it("keeps a single newline as a line break when asked", async () => {
    const { container } = await renderWithI18n(<Markdown breaks text={"a\nb"} />);
    expect(container.querySelectorAll("br").length).toBe(1);
    const plain = await renderWithI18n(<Markdown text={"a\nb"} />);
    expect(plain.container.querySelectorAll("br").length).toBe(0);
  });
});

describe("safeUrl on encoded schemes", () => {
  it("never links an entity-encoded or autolinked script scheme", async () => {
    const text = "[a](&#106;avascript:alert(1)) [b](&#x6A;avascript:alert(1)) [c](jav&#x09;ascript:alert(1)) <javascript:alert(1)> javascript:alert(1)";
    const { container } = await renderWithI18n(<Markdown text={text} />);
    for (const a of container.querySelectorAll("[href]")) expect(a.getAttribute("href")).toMatch(/^(https?:|mailto:)/);
    expect(safeUrl("&#106;avascript:alert(1)")).toBe("");
  });

  it("links a bare https address and a www address safely", async () => {
    const { container } = await renderWithI18n(<Markdown text={"see https://example.com/a and www.example.org"} />);
    for (const a of container.querySelectorAll("a")) {
      expect(a.getAttribute("href")).toMatch(/^https?:\/\//);
      expect(a).toHaveAttribute("rel", "noopener noreferrer");
    }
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

describe("Markdown references (KIN-483)", () => {
  it("shows a file path in inline code as a path chip; other inline code stays code", async () => {
    const { container } = await renderWithI18n(<Markdown text={"Edit `web/src/ui/Markdown.tsx:42` and `go.mod`, then run `make test`."} />);
    const chips = container.querySelectorAll(".chip");
    expect([...chips].map((c) => c.textContent)).toEqual(["web/src/ui/Markdown.tsx:42", "go.mod"]);
    for (const c of chips) expect(c.querySelector("code")).not.toBeNull();
    expect(screen.getByText("make test").closest(".chip")).toBeNull();
    expect(screen.getByText("make test").tagName).toBe("CODE");
  });

  it("links issue keys to their card, but not in code, in links or in standard names", async () => {
    const { container } = await renderWithI18n(
      <MemoryRouter>
        <Markdown text={"Done in KIN-12 and ABC-7 (see [KIN-9](https://example.com)). Not `KIN-3`, UTF-8, SHA-256 or ISO-8601.\n\n```\nKIN-4\n```"} />
      </MemoryRouter>,
    );
    const kin = screen.getByRole("link", { name: "KIN-12" });
    expect(kin).toHaveAttribute("href", "/issues/KIN-12");
    expect(kin).not.toHaveAttribute("target");
    expect(screen.getByRole("link", { name: "ABC-7" })).toHaveAttribute("href", "/issues/ABC-7");
    expect(screen.getByRole("link", { name: /KIN-9/ })).toHaveAttribute("href", "https://example.com");
    expect(container.querySelectorAll("a a")).toHaveLength(0);
    for (const plain of ["KIN-3", "UTF-8", "SHA-256", "ISO-8601", "KIN-4"]) {
      expect(screen.queryByRole("link", { name: plain })).toBeNull();
    }
    await expectAccessible(container);
  });

  it("keeps issue keys as text in a one-line text, which may sit inside a link", async () => {
    const { container } = await renderWithI18n(<Markdown inline text="Fix KIN-7 in `api/x.go`" />);
    expect(container.querySelector("a")).toBeNull();
    expect(container).toHaveTextContent("Fix KIN-7 in api/x.go");
  });

  it("links at most MAX_ISSUE_LINKS issue keys of one text; the rest stay text", async () => {
    const { container } = await renderWithI18n(<Markdown text={"KIN-1 ".repeat(MAX_ISSUE_LINKS + 50)} />);
    expect(container.querySelectorAll("a")).toHaveLength(MAX_ISSUE_LINKS);
    expect(container.textContent!.match(/KIN-1/g)).toHaveLength(MAX_ISSUE_LINKS + 50);
  });

  it("links issue keys without a router as plain links", async () => {
    await renderWithI18n(<Markdown text="See KIN-5." />);
    expect(screen.getByRole("link", { name: "KIN-5" })).toHaveAttribute("href", "/issues/KIN-5");
  });

  it("holds back a table while its head streams in, so the text does not jump into a table", async () => {
    const head = "Steps:\n\n| Step | Repo |";
    const { container } = await renderWithI18n(<Markdown streaming text={head} />);
    expect(container).not.toHaveTextContent("| Step |");
    expect(container).toHaveTextContent("Steps:");
    const done = await renderWithI18n(<Markdown streaming text={head + "\n| --- | --- |\n| api | acme"} />);
    expect(within(done.container).getByRole("table")).toBeInTheDocument();
    // A finished text is shown as it is.
    const final = await renderWithI18n(<Markdown text={head} />);
    expect(final.container).toHaveTextContent("| Step | Repo |");
  });
});

describe("holdUnfinished", () => {
  it.each([
    ["a\n\n| x | y |", "a\n"],
    // KIN-703: a part often ends right after a row; a blank line after it ends the table.
    ["a\n\n| x | y |\n", "a\n"],
    ["a\n\n| x | y |\n\n", "a\n\n| x | y |\n\n"],
    ["a\n\n| x | y |\n| --", "a\n"],
    ["a\n\n| x | y |\n| --- |", "a\n"],
    ["a\n\n| x | y |\n|---|:--:|", "a\n\n| x | y |\n|---|:--:|"],
    ["a\n\n| x | y |\n| - | - |\n| 1", "a\n\n| x | y |\n| - | - |\n| 1"],
    ["```\n| x |", "```\n| x |"],
    ["plain", "plain"],
    // An escaped pipe is no cell border (GFM): the head has two cells, so the two-cell delimiter makes it a table.
    ["| a \\| b | c |\n| - | - |", "| a \\| b | c |\n| - | - |"],
    // A finished delimiter row with another count draws no table in GFM: nothing to wait for, the text is shown.
    ["| a | b |\n| - |\n| c |", "| a | b |\n| - |\n| c |"],
    ["| a | b |\n| - | - | - |\n| c |", "| a | b |\n| - | - | - |\n| c |"],
  ])("%j → %j", (text, want) => {
    expect(holdUnfinished(text)).toBe(want);
  });
});

// KIN-496: a table that scrolls is a labelled region the keyboard can reach; one that fits adds no tab stop.
describe("Markdown table scroll region", () => {
  const TABLE = "| A | B |\n| - | - |\n| 1 | 2 |";
  const widths = (scroll: number, client: number) => {
    const proto = HTMLElement.prototype;
    const sw = Object.getOwnPropertyDescriptor(proto, "scrollWidth");
    const cw = Object.getOwnPropertyDescriptor(proto, "clientWidth");
    Object.defineProperty(proto, "scrollWidth", { configurable: true, get: () => scroll });
    Object.defineProperty(proto, "clientWidth", { configurable: true, get: () => client });
    return () => {
      if (sw) Object.defineProperty(proto, "scrollWidth", sw); else delete (proto as unknown as Record<string, unknown>).scrollWidth;
      if (cw) Object.defineProperty(proto, "clientWidth", cw); else delete (proto as unknown as Record<string, unknown>).clientWidth;
    };
  };

  it("makes an overflowing table a focusable, labelled region (EN)", async () => {
    const restore = widths(700, 300);
    try {
      await renderWithI18n(<Markdown text={TABLE} />);
      const region = screen.getByRole("region", { name: "Table (scrolls sideways)" });
      expect(region).toHaveAttribute("tabindex", "0");
      expect(region).toHaveClass("md-table");
    } finally {
      restore();
    }
  });

  it("labels the region in Russian", async () => {
    const restore = widths(700, 300);
    try {
      await renderWithI18n(<Markdown text={TABLE} />, "ru");
      expect(screen.getByRole("region", { name: "Таблица (прокручивается вбок)" })).toHaveAttribute("tabindex", "0");
    } finally {
      restore();
    }
  });

  it("adds no tab stop and no region when the table fits", async () => {
    const restore = widths(300, 300);
    try {
      const { container } = await renderWithI18n(<Markdown text={TABLE} />);
      expect(screen.queryByRole("region")).toBeNull();
      expect(container.querySelector(".md-table")).not.toHaveAttribute("tabindex");
    } finally {
      restore();
    }
  });

  it("follows the frame's size: gains the region when it starts to overflow, loses it when it fits, disconnects on unmount", async () => {
    let scroll = 300;
    const proto = HTMLElement.prototype;
    Object.defineProperty(proto, "scrollWidth", { configurable: true, get: () => scroll });
    Object.defineProperty(proto, "clientWidth", { configurable: true, get: () => 300 });
    const observer = stubContainerWidth(300);
    const disconnect = vi.spyOn(window.ResizeObserver.prototype, "disconnect");
    try {
      const { unmount } = await renderWithI18n(<Markdown text={TABLE} />);
      expect(screen.queryByRole("region")).toBeNull();
      scroll = 700;
      act(() => observer.resize(300));
      expect(screen.getByRole("region", { name: "Table (scrolls sideways)" })).toHaveAttribute("tabindex", "0");
      scroll = 300;
      act(() => observer.resize(300));
      expect(screen.queryByRole("region")).toBeNull();
      expect(document.querySelector(".md-table")).not.toHaveAttribute("tabindex");
      unmount();
      expect(disconnect).toHaveBeenCalled();
    } finally {
      disconnect.mockRestore();
      observer.restore();
      delete (proto as unknown as Record<string, unknown>).scrollWidth;
      delete (proto as unknown as Record<string, unknown>).clientWidth;
    }
  });
});
