import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { TFunction } from "i18next";
import type { Me, Schedule } from "../../api/types";
import { keys } from "../identity/api";
import type { DeployField, DeployForm } from "./deploy";
import type { Extra } from "./DeployForm";
import type { Deployed } from "./DeployProgress";

/** A request whose answer was lost, and what was there before it: enough to see later what it created. */
export interface Unsure {
  nodeId: string;
  repositoryId: number;
  before: string[];
  labels: string[];
  schedule: Schedule | null;
}

export type Confirm = { oversubscription: boolean; criticalApps: boolean };

/** What the last start is doing or did. */
export interface Outcome {
  running?: boolean;
  /** A confirmation the server or the page asks for, with what was confirmed before it. */
  ask?: { kind: "oversubscribed" | "critical_apps"; confirmed: Confirm };
  /** Why it was refused, worded when shown; with the field it is fixed in, when there is one. */
  refused?: { field?: DeployField; message: (t: TFunction) => string };
  unsure?: Unsure;
  deployed?: Deployed;
}

export interface Draft {
  form: DeployForm;
  extra: Extra;
  advancedOpen: boolean;
  /** The ?server= the form was filled from: a link naming another machine wins over what is kept. */
  server: string;
}

/**
 * The deploy page's memory (KIN-588), outside the component: what was typed, and the running start with its outcome,
 * so leaving the page during a start and coming back never offers the same deploy again. Memory only, per person.
 */
function createStore() {
  let outcome: Outcome = {};
  let seen = false;
  const listeners = new Set<() => void>();
  let draft: Draft | undefined;
  return {
    draft: () => draft,
    keep: (d: Draft | undefined) => void (draft = d),
    get: () => outcome,
    set(next: Outcome) {
      outcome = next;
      seen = false;
      listeners.forEach((f) => f());
    },
    subscribe(f: () => void) {
      listeners.add(f);
      return () => void listeners.delete(f);
    },
    /** The mounted page has shown the current outcome. */
    markSeen: () => void (seen = true),
    /** A new visit: a deployment or a refusal already shown is over. */
    reopen() {
      if (!seen) return;
      outcome = { ...outcome, deployed: undefined, refused: undefined };
      seen = false;
    },
  };
}

export type DeployStore = ReturnType<typeof createStore>;

const stores = new WeakMap<QueryClient, Map<string, DeployStore>>();

export function useDeployStore(): DeployStore {
  const qc = useQueryClient();
  const person = qc.getQueryData<Me | null>(keys.me)?.id ?? "";
  let mine = stores.get(qc);
  if (!mine) stores.set(qc, (mine = new Map()));
  let store = mine.get(person);
  if (!store) mine.set(person, (store = createStore()));
  useState(() => store.reopen());
  return store;
}
