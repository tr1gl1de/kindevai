// KIN-161: a page whose code cannot be fetched (e.g. after a deploy) shows an error with a reload, not a blank screen.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { lazy, Suspense } from "react";
import { describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";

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
});
