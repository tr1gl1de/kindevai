import { useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";

// KIN-569: one request can stand in two places (the task's page and the talk). What the reader typed, the answer on its
// way and what went wrong belong to the request, not to the card, so both show the same. In memory only (KIN-580).

export interface CardState {
  /** The reader's own words, not sent yet. */
  words: string;
  /** The option (or WORDS) whose answer is on its way. */
  sending?: string;
  /** This reader's answer went through here. */
  sent: boolean;
  failed?: string;
}

const EMPTY: CardState = { words: "", sent: false };

function createStore() {
  const cards = new Map<string, CardState>();
  const listeners = new Set<() => void>();
  let version = 0;
  return {
    get: (key: string) => cards.get(key) ?? EMPTY,
    patch: (key: string, change: Partial<CardState>) => {
      cards.set(key, { ...(cards.get(key) ?? EMPTY), ...change });
      version++;
      for (const l of listeners) l();
    },
    version: () => version,
    subscribe: (l: () => void) => {
      listeners.add(l);
      return () => void listeners.delete(l);
    },
  };
}

// The store is an entry of the query cache, so it lives as long as the data the cards are drawn from, and signing out
// (app/queryClient resetUserData drops the cache) forgets what was typed: no code of its own in the first load.
const KEY = ["decision-cards"];
type CardStore = ReturnType<typeof createStore>;

export function cardStoreOf(client: QueryClient): CardStore {
  client.setQueryDefaults(KEY, { gcTime: Number.POSITIVE_INFINITY });
  return client.getQueryData<CardStore>(KEY) ?? client.setQueryData<CardStore>(KEY, createStore())!;
}

export function useCardStore() {
  const client = useQueryClient();
  const [store] = useState(() => cardStoreOf(client));
  return store;
}
