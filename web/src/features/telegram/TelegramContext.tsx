import { createContext, useContext } from "react";
import type { TelegramLaunch } from "./webapp";

/** Launch data when the app runs inside Telegram, null in a normal browser. */
export const TelegramContext = createContext<TelegramLaunch | null>(null);

export function useTelegramLaunch(): TelegramLaunch | null {
  return useContext(TelegramContext);
}

/**
 * Whether the app runs as the Telegram Mini App: Telegram's launch data (initData) was present at start, never a
 * user-agent guess. KIN-456: passkeys are not offered there, because every Telegram webview refuses a WebAuthn
 * ceremony for our RP ID although the API exists (spike KIN-444, KB "Passkeys in the Telegram Mini App webview").
 */
export function useInMiniApp(): boolean {
  return useContext(TelegramContext) !== null;
}
