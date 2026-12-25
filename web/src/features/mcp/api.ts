import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";

// KIN-645: the MCP tokens of the signed-in user. Contract: docs/guide/mcp-api.md (KIN-644).

export type McpMode = "read" | "act";

export interface McpToken {
  id: string;
  name: string;
  mode: McpMode;
  allProjects: boolean;
  projects: { id: string; name: string }[];
  createdAt: string;
  lastUsedAt: string | null;
  expiresAt: string | null;
  /** The last characters of the value. */
  hint: string;
  status: "active" | "expired";
}

export interface McpTokenList {
  serverUrl: string;
  tokens: McpToken[];
}

export interface CreateMcpToken {
  name: string;
  mode: McpMode;
  allProjects: boolean;
  projectIds?: string[];
  /** 0: never expires. */
  expiresInDays: number;
}

export interface CreatedMcpToken {
  token: McpToken;
  value: string;
  serverUrl: string;
}

export const mcpTokensKey = ["mcp-tokens"] as const;

export function useMcpTokens() {
  return useQuery({ queryKey: mcpTokensKey, queryFn: ({ signal }) => api<McpTokenList>("GET", "/api/mcp/tokens", undefined, signal) });
}

/**
 * A plain request, never a mutation or a query: its answer holds the token's value, which must not stay in a cache.
 * The list is read again afterwards (which also shows the sign-in page if the session has ended).
 */
export function useCreateMcpToken() {
  const qc = useQueryClient();
  return async (req: CreateMcpToken) => {
    try {
      return await api<CreatedMcpToken>("POST", "/api/mcp/tokens", req);
    } finally {
      void qc.invalidateQueries({ queryKey: mcpTokensKey });
    }
  };
}

export function useRevokeMcpToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>("DELETE", `/api/mcp/tokens/${encodeURIComponent(id)}`),
    onSettled: () => qc.invalidateQueries({ queryKey: mcpTokensKey }),
  });
}
