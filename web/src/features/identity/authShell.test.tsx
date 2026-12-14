// KIN-187: the setup wizard, the Telegram sign-in error, owner recovery and the 404 page share the sign-in page's
// layout — a centred hero (Kibi, or a danger mark on an error, never both), the title and the brand tagline — and the
// wizard shows its commands as code with a copy button.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import type { Locale } from "../../i18n";

const TAGLINE = { en: "Collective intelligence. Individual care.", ru: "Коллективный интеллект. Индивидуальная забота." };

/** The hero of an auth/system screen: its h1, the tagline and which mark it shows. */
async function hero(title: string, lang: Locale = "en") {
  const h1 = await screen.findByRole("heading", { level: 1, name: title });
  const box = h1.closest(".auth-hero") as HTMLElement | null;
  expect(box, "the h1 sits in the shared auth hero").not.toBeNull();
  expect(within(box!).getByText(TAGLINE[lang])).toBeInTheDocument();
  return {
    kibi: box!.querySelector("svg.kibi"),
    errorMark: box!.querySelector(".auth-mark-error"),
  };
}

describe("one layout for auth and system screens (KIN-187)", () => {
  it.each(["en", "ru"] as const)("setup wizard (%s): Kibi, title, tagline and its commands as code with copy", async (lang) => {
    server.use(http.get("/api/setup/status", () => json({ setupRequired: true })));
    const { container } = await renderApp("/", lang);
    const mark = await hero(lang === "en" ? "Set up Kindevai" : "Настройка Kindevai", lang);
    expect(mark.kibi).toHaveAttribute("aria-hidden", "true");
    expect(mark.errorMark).toBeNull();

    const commands = [...container.querySelectorAll(".cli-command code")].map((c) => c.textContent);
    expect(commands).toEqual(["ai-platform setup-token", "docker compose exec cp ai-platform setup-token"]);
    expect(container.querySelector("code.cli-path")).toHaveTextContent("secrets/setup-token");
    const copy = screen.getAllByRole("button", { name: lang === "en" ? "Copy command" : "Скопировать команду" });
    expect(copy).toHaveLength(2);
    const user = userEvent.setup(); // also installs a clipboard stub
    await user.click(copy[1]!);
    expect(await navigator.clipboard.readText()).toBe("docker compose exec cp ai-platform setup-token");
    await expectAccessible(container);
  });

  it.each(["en", "ru"] as const)("Telegram sign-in failure (%s): the error mark instead of Kibi", async (lang) => {
    const { container } = await renderApp("/login/telegram", lang);
    const mark = await hero(lang === "en" ? "Telegram sign-in failed" : "Не удалось войти через Telegram", lang);
    expect(mark.kibi).toBeNull();
    expect(mark.errorMark).not.toBeNull();
    expect(screen.getByRole("alert")).toHaveTextContent(lang === "en" ? /did not return a sign-in result/ : /Telegram не вернул/);
    expect(screen.getByRole("link", { name: lang === "en" ? "Back to sign in" : "Вернуться ко входу" })).toHaveAttribute("href", "/");
    await expectAccessible(container);
  });

  it("owner recovery without a link: the shared hero, no Kibi, and the error card with a way back", async () => {
    const { container } = await renderApp("/recover");
    const mark = await hero("Recover Owner access");
    expect(mark.kibi).toBeNull();
    expect(screen.getByRole("alert")).toHaveTextContent("This link does not work");
    const card = screen.getByRole("alert").closest(".error-state") as HTMLElement;
    expect(card).not.toBeNull();
    expect(within(card).getByRole("link", { name: "Back to sign in" })).toHaveAttribute("href", "/");
    await expectAccessible(container);
  });

  it.each(["en", "ru"] as const)("404 (%s): Kibi, title, tagline and links to Overview, Tasks and Projects", async (lang) => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const { container } = await renderApp("/no-such-page", lang);
    const mark = await hero(lang === "en" ? "Page not found" : "Страница не найдена", lang);
    expect(mark.kibi).not.toBeNull();
    const main = screen.getByRole("main");
    const names = lang === "en" ? ["Overview", "Tasks", "Projects"] : ["Обзор", "Задачи", "Проекты"];
    const hrefs = ["/", "/tasks", "/projects"];
    const box = main.querySelector(".auth-card") as HTMLElement;
    names.forEach((name, i) => expect(within(box).getByRole("link", { name })).toHaveAttribute("href", hrefs[i]));
    await expectAccessible(container);
  });
});
