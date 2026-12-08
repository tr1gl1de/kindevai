// KIN-165: short help with "Learn more", and dates that read relatively for recent moments.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Intro } from "./Intro";
import { RelativeTime } from "./RelativeTime";

describe("Intro", () => {
  it("shows one sentence and folds the detail behind Learn more", async () => {
    const { container } = await renderWithI18n(<Intro text="Short help." more="All the detail." />);
    expect(screen.getByText("Short help.")).toBeVisible();
    const more = screen.getByText("Learn more");
    expect(screen.getByText("All the detail.")).not.toBeVisible();
    await userEvent.click(more);
    expect(screen.getByText("All the detail.")).toBeVisible();
    await expectAccessible(container);
  });

  it("has no disclosure without detail, and says Learn more in Russian", async () => {
    await renderWithI18n(<Intro text="Short." />);
    expect(screen.queryByText("Learn more")).toBeNull();
    await renderWithI18n(<Intro text="Коротко." more="Подробно." />, "ru");
    expect(screen.getByText("Подробнее")).toBeInTheDocument();
  });
});

describe("RelativeTime", () => {
  it("reads relatively within a week and keeps the absolute time in the title", async () => {
    const iso = new Date(Date.now() - 3 * 3600_000).toISOString();
    await renderWithI18n(<RelativeTime iso={iso} />);
    const time = screen.getByText("3 hr. ago");
    expect(time.tagName).toBe("TIME");
    expect(time).toHaveAttribute("dateTime", iso);
    expect(time.title).toMatch(String(new Date(iso).getFullYear()));
  });

  it("shows the date beyond a week", async () => {
    await renderWithI18n(<RelativeTime iso="2020-03-04T10:00:00Z" />);
    expect(screen.getByText(/Mar 4, 2020/)).toBeInTheDocument();
  });
});
