// KIN-161: a page whose code cannot be fetched (e.g. after a deploy) shows an error with a reload, not a blank screen.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { lazy, Suspense } from "react";
import { I18nextProvider } from "react-i18next";
import { describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";
import { page } from "./page";

const Broken = lazy(() => Promise.reject(new Error("Failed to fetch dynamically imported module")));

describe("ChunkErrorBoundary", () => {
  it("offers a reload when a page's code fails to load, in English and Russian", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const reload = vi.fn<() => void>();
    const ui = (
      <ChunkErrorBoundary reload={reload}>
        <Suspense fallback={null}>
          <Broken />
        </Suspense>
      </ChunkErrorBoundary>
    );
    const { unmount } = await renderWithI18n(ui);
    expect(await screen.findByRole("alert")).toHaveTextContent("This page could not be loaded");
    await userEvent.click(screen.getByRole("button", { name: "Reload" }));
    expect(reload).toHaveBeenCalledOnce();
    unmount();
    await renderWithI18n(ui, "ru");
    expect(await screen.findByRole("button", { name: "Перезагрузить" })).toBeInTheDocument();
    vi.restoreAllMocks();
  });

  // KIN-283: each render after the failure used to start the download again, thousands of times, and showed no error.
  it("asks for a page's code twice, then says that it failed, and tries again when the page is opened later", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    let up = false;
    const load = vi.fn<() => Promise<{ Hello: () => string }>>(() => (up ? Promise.resolve({ Hello: () => "Hello" }) : Promise.reject(new Error("Failed to fetch"))));
    const Hello = page(load, "Hello");
    const ui = (key: string) => (
      <ChunkErrorBoundary key={key}>
        <Suspense fallback={null}>
          <Hello />
        </Suspense>
      </ChunkErrorBoundary>
    );
    const { i18n, rerender } = await renderWithI18n(ui("a"));
    expect(await screen.findByRole("alert")).toHaveTextContent("This page could not be loaded");
    expect(load).toHaveBeenCalledTimes(2);
    up = true;
    const asked = load.mock.calls.length;
    // The failure is forgotten after a moment; until then a new visit still says so.
    for (let visit = 0; load.mock.calls.length === asked && visit < 100; visit++) {
      rerender(<I18nextProvider i18n={i18n}>{ui(`visit ${visit}`)}</I18nextProvider>);
      await new Promise((r) => setTimeout(r, 50));
    }
    expect(await screen.findByText("Hello")).toBeInTheDocument();
    vi.restoreAllMocks();
  });
});
