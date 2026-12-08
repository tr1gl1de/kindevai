// KIN-120: Kibi, the Kindevai mascot, appears in benign empty states only — never on errors (Brand System v1.0).
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithI18n } from "../test/render";
import { MemoryRouter } from "react-router";
import { EmptyState, ErrorState, PageError, PageSkeleton } from "./feedback";

const kibi = (root: HTMLElement) => root.querySelectorAll("svg.kibi");

describe("Kibi in feedback states", () => {
  it("greets an empty state with the idle Kibi, hidden from assistive technology", async () => {
    const { container } = await renderWithI18n(<EmptyState title="No projects yet" />);
    const [mascot, ...rest] = kibi(container);
    expect(rest).toEqual([]);
    expect(mascot).toHaveAttribute("aria-hidden", "true");
    expect(mascot).toHaveAttribute("data-mood", "idle");
    expect(screen.getByRole("heading", { name: "No projects yet" })).toBeInTheDocument();
  });

  it("shows the success Kibi when an empty list means all is done", async () => {
    const { container } = await renderWithI18n(<EmptyState title="No active alerts" mood="success" />);
    expect(kibi(container)[0]).toHaveAttribute("data-mood", "success");
  });

  it("leaves Kibi out of a small empty list inside a page section", async () => {
    const { container } = await renderWithI18n(<EmptyState title="No invitations" mood="none" />);
    expect(kibi(container)).toHaveLength(0);
    expect(screen.getByRole("heading", { name: "No invitations" })).toBeInTheDocument();
  });

  it("never shows Kibi on an error", async () => {
    const { container } = await renderWithI18n(<ErrorState message="Cannot reach the control plane." onRetry={() => {}} />);
    expect(screen.getByRole("alert")).toHaveTextContent("Cannot reach the control plane.");
    expect(kibi(container)).toHaveLength(0);
  });
});

// KIN-187: one error pattern for pages and sections — a danger-toned card with an icon, a title, the reason and the
// next steps; a page keeps its heading and back link around it.
describe("ErrorState", () => {
  it("shows a titled, danger-toned card with an icon, the reason and Try again", async () => {
    let retried = 0;
    const { container } = await renderWithI18n(<ErrorState message="Cannot reach the server." onRetry={() => retried++} />);
    const card = container.querySelector(".error-state");
    expect(card).toHaveAttribute("data-tone", "danger");
    expect(card?.querySelector("svg.error-state-icon")).toHaveAttribute("aria-hidden", "true");
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("This could not be loaded");
    expect(alert).toHaveTextContent("Cannot reach the server.");
    screen.getByRole("button", { name: "Try again" }).click();
    expect(retried).toBe(1);
  });

  it("takes its own title and a back action, in Russian too", async () => {
    await renderWithI18n(
      <MemoryRouter>
        <ErrorState title="Ссылка недействительна" message="Попросите новую." back={{ to: "/", label: "Ко входу" }} />
      </MemoryRouter>,
      "ru",
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Ссылка недействительна");
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByRole("link", { name: "Ко входу" })).toHaveAttribute("href", "/");
  });

  it("uses the Russian default title", async () => {
    await renderWithI18n(<ErrorState message="Сервер недоступен." onRetry={() => {}} />, "ru");
    expect(screen.getByRole("alert")).toHaveTextContent("Не удалось загрузить");
    expect(screen.getByRole("button", { name: "Повторить" })).toBeInTheDocument();
  });
});

describe("PageError", () => {
  it("keeps the page heading and the back link above the error card", async () => {
    await renderWithI18n(
      <MemoryRouter>
        <PageError title="Runner" back={{ to: "/runners", label: "All runners" }} message="Server error." onRetry={() => {}} />
      </MemoryRouter>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "Runner" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "All runners" })).toHaveAttribute("href", "/runners");
    expect(screen.getByRole("alert")).toHaveTextContent("Server error.");
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

describe("PageSkeleton", () => {
  it("keeps the back link while a detail page loads", async () => {
    const { container } = await renderWithI18n(
      <MemoryRouter>
        <PageSkeleton back={{ to: "/tasks", label: "All tasks" }} />
      </MemoryRouter>,
    );
    expect(screen.getByRole("link", { name: "All tasks" })).toHaveAttribute("href", "/tasks");
    expect(container.querySelector('[aria-busy="true"]')).not.toBeNull();
    expect(screen.queryByRole("heading")).toBeNull();
  });
});
