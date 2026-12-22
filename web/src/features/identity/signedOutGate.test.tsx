// KIN-605: a sign-in chunk that will not load, and the early request for a returning signed-out browser.
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nextProvider } from "react-i18next";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createI18n, type Locale } from "../../i18n";
import { forgetDrafts } from "../request/forget";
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
  vi.restoreAllMocks(); // navigator.onLine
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

  // Vite counts a stylesheet that failed as loaded: the next import of the chunk succeeds, unstyled.
  const noStyles = () => Promise.reject(new Error("Unable to preload CSS for /assets/AuthLayout-x.css"));

  it("reloads at once, without a second import, when its stylesheet did not load", async () => {
    const load = vi.fn<() => Promise<Screens>>(() => Promise.resolve(screens)).mockImplementationOnce(noStyles);
    const reload = vi.fn<() => void>();
    await show(createSignedOut(load, reload));
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(load).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
  });

  it("does the same when the stylesheet failed in the request made at start", async () => {
    const load = vi.fn<() => Promise<Screens>>(() => Promise.resolve(screens)).mockImplementationOnce(noStyles);
    const reload = vi.fn<() => void>();
    rememberSignedOut(null);
    preloadSignedOut(false, load);
    await show(createSignedOut(load, reload));
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("may reload again for a later release once the reload landed on a signed-in person", async () => {
    const reload = vi.fn<() => void>();
    sessionStorage.setItem("kindevai.sign-in-reloaded", "1");
    rememberSignedOut({ id: "u1" });
    await show(createSignedOut(gone, reload));
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  });

  it("asks for the chunk at start in the Mini App, whatever was answered last", () => {
    const load = vi.fn<() => Promise<Screens>>(() => Promise.resolve(screens));
    preloadSignedOut(true, load);
    expect(load).toHaveBeenCalledTimes(1);
  });

  it("does not take the drafts' note of a sign-out for the session probe's answer", () => {
    const load = vi.fn<() => Promise<Screens>>(() => Promise.resolve(screens));
    forgetDrafts();
    preloadSignedOut(false, load);
    expect(load).not.toHaveBeenCalled();
  });

  it("asks for the chunk at start only where the last answer was signed out", () => {
    const load = vi.fn<() => Promise<Screens>>(() => Promise.resolve(screens));
    preloadSignedOut(false, load);
    rememberSignedOut(undefined); // not answered yet
    preloadSignedOut(false, load);
    expect(load).not.toHaveBeenCalled();
    rememberSignedOut(null);
    preloadSignedOut(false, load);
    expect(load).toHaveBeenCalledTimes(1);
    rememberSignedOut({ id: "u1" });
    preloadSignedOut(false, load);
    expect(load).toHaveBeenCalledTimes(1);
  });
});
