import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { resetUserData } from "../../app/queryClient";
import { cardStoreOf } from "./cardState";

describe("what the decision cards keep in memory (KIN-569)", () => {
  it("is forgotten on sign-out: no typed text survives the session", () => {
    const client = new QueryClient();
    const store = cardStoreOf(client);
    store.patch("u1/d1", { words: "my secret answer" });
    expect(cardStoreOf(client).get("u1/d1").words).toBe("my secret answer");
    resetUserData(client);
    expect(cardStoreOf(client)).not.toBe(store);
    expect(cardStoreOf(client).get("u1/d1").words).toBe("");
  });
});
