import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider, useTranslation } from "react-i18next";
import { describe, expect, it } from "vitest";
import { LOCALE_STORAGE_KEY, createI18n, loadFullCatalogue } from ".";
import { resources } from "./resources";
import { LanguageSwitcher } from "./LanguageSwitcher";

function Title() {
  const { t } = useTranslation();
  return <h1>{t("app.title")}</h1>;
}

function flatKeys(obj: object, prefix = ""): string[] {
  return Object.entries(obj).flatMap(([k, v]) =>
    typeof v === "object" && v !== null ? flatKeys(v as object, `${prefix}${k}.`) : [`${prefix}${k}`],
  );
}

describe("resources", () => {
  it("ru defines exactly the keys of en, none empty", () => {
    expect(flatKeys(resources.ru.translation).sort()).toEqual(flatKeys(resources.en.translation).sort());
    const leaves = JSON.stringify(resources.ru.translation);
    expect(leaves).not.toContain('""');
  });
});

describe("createI18n", () => {
  it.each([
    ["ru-RU", "ru"],
    ["en-GB", "en"],
    ["de-DE", "en"],
  ])("browser language %s resolves to %s", async (lng, want) => {
    const i18n = await createI18n({ lng });
    expect(i18n.resolvedLanguage).toBe(want);
  });
});

describe("LanguageSwitcher", () => {
  it("switches language, remembers the choice and updates <html lang>", async () => {
    localStorage.removeItem(LOCALE_STORAGE_KEY);
    const i18n = await createI18n({ lng: "en" });
    render(
      <I18nextProvider i18n={i18n}>
        <Title />
        <LanguageSwitcher />
      </I18nextProvider>,
    );
    expect(screen.getByRole("heading")).toHaveTextContent(resources.en.translation.app.title);
    await userEvent.selectOptions(screen.getByRole("combobox", { name: "Language" }), "ru");
    // The Russian catalogue loads on demand (KIN-161): the page switches once it has arrived.
    expect(await screen.findByRole("heading", { name: resources.ru.translation.app.title })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Язык" })).toHaveValue("ru");
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe("ru");
    expect(document.documentElement.lang).toBe("ru");
  });
});

// KIN-174: the first visit loads the core strings only; any other page waits for the rest of the catalogue.
describe("core and full catalogue", () => {
  it("starts with the core strings and has every key once the full catalogue is loaded", async () => {
    const i18n = await createI18n({ lng: "en" });
    expect(i18n.t("overview.title")).toBe(resources.en.translation.overview.title);
    expect(i18n.exists("audit.title")).toBe(false);
    await loadFullCatalogue(i18n);
    expect(i18n.t("audit.title")).toBe(resources.en.translation.audit.title);
    expect(i18n.t("overview.title")).toBe(resources.en.translation.overview.title);
  });

  it("loads a language chosen after the full catalogue in full", async () => {
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    await i18n.changeLanguage("ru");
    expect(i18n.t("audit.title")).toBe(resources.ru.translation.audit.title);
    expect(i18n.t("app.title")).toBe(resources.ru.translation.app.title);
  });

  it("keeps the saved language first, then the browser language, and remembers the choice", async () => {
    localStorage.setItem(LOCALE_STORAGE_KEY, "ru");
    expect((await createI18n()).resolvedLanguage).toBe("ru");
    localStorage.removeItem(LOCALE_STORAGE_KEY);
    const i18n = await createI18n();
    expect(i18n.resolvedLanguage).toBe(navigator.language.startsWith("ru") ? "ru" : "en");
    await i18n.changeLanguage("ru");
    expect(localStorage.getItem(LOCALE_STORAGE_KEY)).toBe("ru");
    localStorage.removeItem(LOCALE_STORAGE_KEY);
  });
});
