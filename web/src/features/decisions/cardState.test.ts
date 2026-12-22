import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import { resetUserData } from "../../app/queryClient";
import { cardStoreOf } from "./cardState";

describe("what the decision cards keep in memory (KIN-569)", () => {
  it("is forgotten on sign-out: no typed text survives the session", () => {
    const client = new QueryClient();
    const store = cardStoreOf(client);
    store.patch("u1/d1", { words: "my secret answer" });
    const drawn = vi.fn<() => void>();
    store.subscribe(drawn);
    resetUserData(client);
    expect(store.get("u1/d1").words).toBe("");
    expect(drawn).toHaveBeenCalled();
  });
});
