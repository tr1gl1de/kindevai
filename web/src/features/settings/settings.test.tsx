import { screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { json, owner, server } from "../../test/msw";
import { renderApp } from "../../test/render";

describe("settings hub", () => {
  it("lists the sections as rows of one list (KIN-681)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/settings");
    const list = (await screen.findByRole("link", { name: "Network" })).closest("ul");
    expect(list).toHaveClass("settings-list");
    expect(list!.querySelector(".card")).toBeNull();
  });
});
