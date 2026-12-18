import { useEffect, useRef } from "react";
import { useLocation, useNavigate } from "react-router";
import { navPageOf } from "../../app/navigation";
import { useTelegramLaunch } from "./TelegramContext";
import { onTelegramEvent } from "./client";
import { postEvent, setupBackButton, setupMainButton } from "./webapp";

const DETAIL = /^\/(projects|tasks|machines|github-runners|approvals)\/[^/]+$/;
const REVISION = /^(\/tasks\/[^/]+)\/plan\/revisions\/[^/]+$/;
const TALK = /^(\/tasks\/[^/]+)\/talk$/; // KIN-395: the talk with the agent, a screen after its task

const CHAT = /^(\/(?:tasks|projects)\/[^/]+)\/chat$/; // KIN-428, KIN-542: the chat, a screen after its task / project
const BOARD = /^\/projects\/[^/]+\/board$/;
const CARD = /^\/issues\/[^/]+$/;

/** The list page above a detail page, or null for top-level pages (which get no Back button). */
export function parentPath(pathname: string): string | null {
  const revision = REVISION.exec(pathname);
  if (revision) return revision[1]!;
  const talk = TALK.exec(pathname);
  if (talk) return talk[1]!;
  const chat = CHAT.exec(pathname);
  if (chat) return chat[1]!;
  // KIN-249: a board is under its project; a card opened by a link leads to the last board.
  if (BOARD.test(pathname)) return pathname.replace(/\/board$/, "");
  if (CARD.test(pathname)) return "/board";
  if (/^\/machines\/[^/]+\/policy$/.test(pathname)) return pathname.replace(/\/policy$/, "");
  const detail = DETAIL.exec(pathname);
  if (detail) return `/${detail[1]}`;
  if (pathname.startsWith("/audit/")) return "/audit";
  if (pathname === "/queues") return "/inbox"; // KIN-274: opened from "Waiting for you"
  // KIN-271: a section of the settings hub.
  return navPageOf(pathname) === "settings" && pathname !== "/settings" ? "/settings" : null;
}

/**
 * Telegram's Back button on detail pages of the Mini App (KIN-163): goes back in history, or to the list page when
 * the detail page was opened first (a notification's deep link). Pages keep their own "All tasks"-style links.
 */
export function useTelegramBackButton() {
  const tg = useTelegramLaunch();
  const location = useLocation();
  const navigate = useNavigate();
  const parent = parentPath(location.pathname);
  // React Router keys the first location of a session "default": there is no page of ours to go back to. A list
  // page opened in its place is marked so its own detail-parent (a revision's task) does the same.
  const first = location.key === "default" || (location.state as { tgFirst?: boolean } | null)?.tgFirst === true;

  useEffect(() => {
    if (!tg) return;
    setupBackButton(parent !== null);
    if (parent === null) return;
    return onTelegramEvent((eventType) => {
      if (eventType !== "back_button_pressed") return;
      if (first) void navigate(parent, { replace: true, state: { tgFirst: true } });
      else void navigate(-1);
    });
  }, [tg, parent, first, navigate]);
}

/** Allows or stops closing the Mini App with a downward swipe over the page (Bot API 7.7; older clients ignore it). */
function setupVerticalSwipes(allowed: boolean) {
  postEvent("web_app_setup_swipe_behavior", { allow_vertical_swipe: allowed });
}

/**
 * Keeps Telegram from minimising the Mini App on a downward swipe while the page is open (KIN-249): on the board the
 * same gesture drags a card. The app still closes from Telegram's header.
 */
export function useTelegramNoSwipeClose() {
  const tg = useTelegramLaunch();
  useEffect(() => {
    if (!tg) return;
    setupVerticalSwipes(false);
    return () => setupVerticalSwipes(true);
  }, [tg]);
}

/** useTelegramBackButton as a component: the shell loads it only inside Telegram. */
export function TelegramBackButton() {
  useTelegramBackButton();
  return null;
}

export interface MainButtonOptions {
  text: string;
  onClick: () => void;
  /** Shown with a spinner and inactive while the action runs. */
  busy?: boolean;
  disabled?: boolean;
  /** The page has no such action now. */
  hidden?: boolean;
}

/**
 * Puts a page's primary action on Telegram's Main button inside the Mini App (KIN-163); the page keeps its own
 * button, which is the action everywhere else. Hidden again when the page goes away.
 */
export function useTelegramMainButton({ text, onClick, busy = false, disabled = false, hidden = false }: MainButtonOptions) {
  const tg = useTelegramLaunch();
  const click = useRef(onClick);
  useEffect(() => {
    click.current = onClick;
  });
  const active = !busy && !disabled;

  useEffect(() => {
    if (!tg) return;
    if (hidden) {
      setupMainButton({ is_visible: false });
      return;
    }
    setupMainButton({ is_visible: true, is_active: active, is_progress_visible: busy, text });
    const stop = onTelegramEvent((eventType) => {
      if (eventType === "main_button_pressed" && active) click.current();
    });
    return () => {
      stop();
      setupMainButton({ is_visible: false });
    };
  }, [tg, hidden, active, busy, text]);
}
