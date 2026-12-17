import { screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { json, owner, server } from "../../test/msw";
import { renderApp } from "../../test/render";

describe("settings hub", () => {
  it("lists the sections as card-rows, so compact density turns them into rows (KIN-469)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/settings");
    const list = (await screen.findByRole("link", { name: "Network" })).closest("ul");
    expect(list).toHaveClass("settings-list", "card-rows");
  });
});
