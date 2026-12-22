// KIN-605: a sign-in chunk that will not load, and the early request for a returning signed-out browser.
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nextProvider } from "react-i18next";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createI18n, type Locale } from "../../i18n";
import { createSignedOut, preloadSignedOut, rememberSignedOut } from "./signedOutGate";

type Screens = typeof import("./SignedOutScreens");
const screens = { SignedOutScreens: () => <h1>Sign-in screens</h1> } as unknown as Screens;
const gone = () => Promise.reject(new Error("stale hash"));

async function show(Gate: ReturnType<typeof createSignedOut>, locale: Locale = "en") {
  const i18n = await createI18n({ lng: locale });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <I18nextProvider i18n={i18n}>
        <Gate fallback={<p>waiting</p>} />
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

describe("signed-out screens (KIN-605)", () => {
  it("shows the fallback until the chunk arrives", async () => {
    await show(createSignedOut(() => Promise.resolve(screens), vi.fn<() => void>()));
    expect(screen.getByText("waiting")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Sign-in screens" })).toBeInTheDocument();
  });

  it("reloads the page once when a release removed the chunk", async () => {
    const reload = vi.fn<() => void>();
    await show(createSignedOut(gone, reload));
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(screen.getByText("waiting")).toBeInTheDocument();
  });

  it.each([
    ["en", "This page could not be loaded. The app may have been updated: reload to continue.", "Try again"],
    ["ru", "", "Повторить"],
  ] as const)("says so and offers a retry when the reload did not help (%s)", async (locale, text, retry) => {
    sessionStorage.setItem("kindevai.sign-in-reloaded", "1");
    const reload = vi.fn<() => void>();
    await show(createSignedOut(gone, reload), locale);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(text || /[а-я]/i);
    expect(reload).not.toHaveBeenCalled();
    expect(screen.getByRole("main")).toContainElement(alert);
    await userEvent.setup().click(screen.getByRole("button", { name: retry }));
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("does not reload without a network: the browser would show its own error page", async () => {
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const reload = vi.fn<() => void>();
    await show(createSignedOut(gone, reload));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(reload).not.toHaveBeenCalled();
  });

  it("asks for the chunk at start only where the last answer was signed out", () => {
    const load = vi.fn<() => Promise<Screens>>(() => Promise.resolve(screens));
    preloadSignedOut(load);
    rememberSignedOut(undefined); // not answered yet
    preloadSignedOut(load);
    expect(load).not.toHaveBeenCalled();
    rememberSignedOut(null);
    preloadSignedOut(load);
    expect(load).toHaveBeenCalledTimes(1);
    rememberSignedOut({ id: "u1" });
    preloadSignedOut(load);
    expect(load).toHaveBeenCalledTimes(1);
  });
});
