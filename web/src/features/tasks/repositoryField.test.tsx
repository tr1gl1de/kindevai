import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { screen } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { json, server } from "../../test/msw";
import { renderWithI18n } from "../../test/render";
import { RepositoryField } from "./RepositoryField";

describe("the repository to start in, chosen in a form (KIN-632)", () => {
  it("says of one that left the project that another one has to be chosen: the server refuses the form", async () => {
    server.use(http.get("/api/projects/p1/repositories", () => json({ repositories: [{ name: "acme/api" }, { name: "acme/web" }] })));
    await renderWithI18n(
      <QueryClientProvider client={new QueryClient()}>
        <RepositoryField projectId="p1" value="acme/gone" onChange={() => {}} />
      </QueryClientProvider>,
    );
    const field = await screen.findByLabelText("Start in repository");
    expect(field).toHaveAccessibleDescription("acme/gone is no longer in this project. Choose another one.");
  });
});
