import { MutationCache, QueryCache, QueryClient, type Query, type QueryClientConfig } from "@tanstack/react-query";
import { isApiError } from "../api/client";
import { keys } from "../features/identity/api";
import { refused } from "../ui/stale";

/** Removes everything a signed-in user could see, keeping only the gate's own state. */
export function resetUserData(qc: QueryClient) {
  qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
}

/**
 * Query client whose caches react to an expired session anywhere in the app: the user is shown the sign-in page
 * and no data of the previous session survives.
 */
export function createQueryClient(config: QueryClientConfig = {}) {
  /**
   * KIN-574: what is refused (403, 404) until a read of it succeeds again, by scope: `meta.scope` where one right covers
   * several keys (the searches of a board), else the query itself.
   */
  const refusals = new Map<string, Error>();
  const scopeOf = (q: Pick<Query, "meta" | "queryHash">) => (q.meta?.scope as string | undefined) ?? q.queryHash;
  const onError = (e: unknown) => {
    if (isApiError(e, "unauthenticated")) {
      resetUserData(qc);
      qc.setQueryData(keys.me, null);
    }
  };
  const queryCache = new QueryCache({
    onError: (e, query) => {
      // What the server now refuses is forgotten, so no later failure or remount can bring it back.
      if (isApiError(e) && (e.status === 403 || e.status === 404)) {
        const scope = scopeOf(query);
        refusals.set(scope, e);
        for (const q of queryCache.findAll({ predicate: (x) => scopeOf(x) === scope })) q.setState({ data: undefined, error: e, status: "error" });
      } else {
        // A refusal holds until a success: a later failure to answer does not replace it, nor bring its actions back.
        const held = isApiError(e, "unauthenticated") ? undefined : refusals.get(scopeOf(query));
        if (held) query.setState({ data: undefined, error: held });
        else if (refused(e)) query.setState({ data: undefined });
      }
      onError(e);
    },
    onSuccess: (_, query) => refusals.delete(scopeOf(query)),
  });
  // react-query shows a query without data as pending while it asks again, placeholder and all: a refused one stays in
  // its refusal, on the screen too, so Try again keeps the focus.
  // Forgotten with the last read of its scope (a sign-out removes them all).
  queryCache.subscribe((event) => {
    const scope = scopeOf(event.query);
    const error = refusals.get(scope);
    if (!error) return;
    if (event.type === "updated" && event.action.type === "fetch") event.query.setState({ status: "error", error });
    else if (event.type === "removed" && !queryCache.findAll({ predicate: (x) => scopeOf(x) === scope }).length) refusals.delete(scope);
  });
  // KIN-581: nothing is held back by react-query while there is no network. A read fails and is told as any other failure
  // (ui/stale), and is made again once requests get through. A change fails at once: approving, merging, stopping or
  // deploying is never done later by itself. What may wait, a chat message, waits in sight (features/request/unsent.ts).
  const defaultOptions = {
    ...config.defaultOptions,
    queries: { networkMode: "always", refetchOnReconnect: true, ...config.defaultOptions?.queries },
    mutations: { networkMode: "always", ...config.defaultOptions?.mutations },
  } as const;
  const qc: QueryClient = new QueryClient({ ...config, defaultOptions, queryCache, mutationCache: new MutationCache({ onError }) });
  return qc;
}
