// KIN-174: pages load with the rest of the catalogue; a failed load is retried on the next visit.
import { Suspense, type ReactElement } from "react";
import { I18nextProvider, useTranslation } from "react-i18next";
import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { createI18n } from "../i18n";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";
import { page } from "./page";

function Audit() {
  const { t } = useTranslation();
  return <h1>{t("audit.title")}</h1>;
}

const mount = async (ui: ReactElement) => {
  const i18n = await createI18n({ lng: "en" });
  return render(
    <I18nextProvider i18n={i18n}>
      <ChunkErrorBoundary>
        <Suspense fallback={null}>{ui}</Suspense>
      </ChunkErrorBoundary>
    </I18nextProvider>,
  );
};

describe("page", () => {
  it("renders a page once the rest of the catalogue has arrived", async () => {
    const Page = page(() => Promise.resolve({ Audit }), "Audit");
    await mount(<Page />);
    expect(await screen.findByRole("heading", { name: "Audit log" })).toBeInTheDocument();
  });

  it("tries again after a failed load instead of keeping the failure", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const load = vi
      .fn<() => Promise<{ Audit: typeof Audit }>>()
      .mockRejectedValueOnce(new Error("Failed to fetch dynamically imported module"))
      .mockResolvedValue({ Audit });
    const Page = page(load, "Audit");
    await mount(<Page />);
    expect(await screen.findByRole("heading", { name: "Audit log" })).toBeInTheDocument();
    expect(load).toHaveBeenCalledTimes(2);
    vi.restoreAllMocks();
  });
});
