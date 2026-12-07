import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { MarkdownView } from "./markdown";

describe("MarkdownView", () => {
  it("renders headings, lists, code, emphasis and quotes as elements", () => {
    render(<MarkdownView text={"# Title\n\nSome **bold** and *it* and `code`.\n\n- one\n- two\n\n1. first\n\n> quoted\n\n```go\nfmt.Println()\n```\n\n---"} />);
    expect(screen.getByRole("heading", { level: 3, name: "Title" })).toBeInTheDocument();
    expect(screen.getByText("bold").tagName).toBe("STRONG");
    expect(screen.getByText("it").tagName).toBe("EM");
    expect(screen.getByText("code").tagName).toBe("CODE");
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    expect(screen.getByText("quoted").closest("blockquote")).not.toBeNull();
    expect(screen.getByText("fmt.Println()").closest("pre")).not.toBeNull();
    expect(document.querySelector("hr")).not.toBeNull();
  });

  it("keeps raw HTML as text and never runs scripts", () => {
    const w = window as unknown as { pwned?: boolean };
    const { container } = render(
      <MarkdownView text={'<script>window.pwned = true</script>\n\n<img src=x onerror="window.pwned=true">\n\n<b>bold?</b>'} />,
    );
    expect(container.querySelector("script, img, b, iframe")).toBeNull();
    expect(container.textContent).toContain("<script>window.pwned = true</script>");
    expect(w.pwned).toBeUndefined();
  });

  it("links only http(s) and mailto, opening safely; other schemes and images stay text", () => {
    const { container } = render(
      <MarkdownView text={"[site](https://example.com) [bad](javascript:alert(1)) [mail](mailto:a@b.c) ![pic](https://x/y.png)"} />,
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
});

describe("MarkdownView on hostile input", () => {
  it("renders a megabyte of pathological lines quickly and keeps snake_case words intact", () => {
    const evil = [`# a${" ".repeat(200_000)}x`, `${"- ".repeat(50_000)}y`, `---${" -".repeat(100_000)}z`,
      `#${" ".repeat(9_000)}x`, `${"[".repeat(1_999)}`, `${"_a".repeat(4_000)}`, `${" ".repeat(9_000)}-x`].join("\n");
    const start = performance.now();
    render(<MarkdownView text={`${evil}\n\nuse my_var_name here`} />);
    expect(performance.now() - start).toBeLessThan(2000);
    expect(screen.getByText(/my_var_name/)).toBeInTheDocument();
  });
});
