// KIN-163: inside the Telegram Mini App detail pages show Telegram's Back button, a page's primary action can sit
// on Telegram's Main button (the in-page button stays as the web fallback), and safe-area insets reach the CSS.
import { act, render, screen } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { OldMachineAddress } from "../machines/OldMachineAddress";
import { StartRedirect } from "./StartRedirect";
import { TelegramContext } from "./TelegramContext";
import { parentPath, useTelegramBackButton, useTelegramMainButton, useTelegramNoSwipeClose, type MainButtonOptions } from "./buttons";
import { followSafeArea } from "./client";
import type { TelegramLaunch } from "./webapp";

const launch: TelegramLaunch = { initData: "query_id=AAQ&hash=abc", startParam: "", languageCode: "en" };

type Receiver = { receiveEvent?(type: string, data: unknown): void };
const host = window as unknown as {
  Telegram?: { WebView?: Receiver };
  TelegramGameProxy?: Receiver;
  TelegramWebviewProxy?: { postEvent(type: string, data: string): void };
};
const postEvent = vi.fn<(type: string, data: string) => void>();
const sent = (type: string) => postEvent.mock.calls.filter(([t]) => t === type).map(([, d]) => JSON.parse(d) as unknown);
const receive = (type: string, data: unknown = {}) => act(() => host.Telegram?.WebView?.receiveEvent?.(type, data));

beforeEach(() => {
  host.TelegramWebviewProxy = { postEvent };
});
afterEach(() => {
  delete host.Telegram;
  delete host.TelegramGameProxy;
  delete host.TelegramWebviewProxy;
  postEvent.mockReset();
  const root = document.documentElement;
  for (const name of [...root.style].filter((p) => p.startsWith("--tg-"))) root.style.removeProperty(name);
});

function Where() {
  useTelegramBackButton();
  return <p data-testid="where">{useLocation().pathname}</p>;
}

const at = (entries: string[], tg: TelegramLaunch | null = launch) =>
  render(
    <MemoryRouter initialEntries={entries} initialIndex={entries.length - 1}>
      <TelegramContext.Provider value={tg}>
        <Where />
      </TelegramContext.Provider>
    </MemoryRouter>,
  );

describe("Telegram Back button", () => {
  it("knows the list page above each detail page", () => {
    expect(parentPath("/tasks/T1")).toBe("/tasks");
    expect(parentPath("/tasks/T1/plan/revisions/2")).toBe("/tasks/T1");
    expect(parentPath("/tasks/T1/talk")).toBe("/tasks/T1"); // KIN-395
    expect(parentPath("/tasks/T1/chat")).toBe("/tasks/T1"); // KIN-428
    expect(parentPath("/projects/P1/chat")).toBe("/projects/P1"); // KIN-542
    expect(parentPath("/projects/P1")).toBe("/projects");
    expect(parentPath("/machines/R1")).toBe("/machines");
    expect(parentPath("/machines/add")).toBe("/machines");
    expect(parentPath("/machines/R1/policy")).toBe("/machines/R1");
    expect(parentPath("/approvals/A1")).toBe("/approvals");
    expect(parentPath("/projects/P1/board")).toBe("/projects/P1"); // KIN-249
    expect(parentPath("/issues/PAY-4")).toBe("/board");
    expect(parentPath("/tasks")).toBeNull();
    expect(parentPath("/")).toBeNull();
    // KIN-271: the sections of the settings hub, whatever their address.
    for (const p of ["/settings/telegram", "/users", "/audit", "/infrastructure/storage"]) expect(parentPath(p)).toBe("/settings");
    expect(parentPath("/audit/review")).toBe("/audit");
    expect(parentPath("/settings")).toBeNull();
    expect(parentPath("/github-runners/R1")).toBe("/github-runners");
  });

  it("is shown on a detail page and goes back in history when pressed", () => {
    at(["/tasks", "/tasks/T1"]);
    expect(sent("web_app_setup_back_button").at(-1)).toEqual({ is_visible: true });
    receive("back_button_pressed");
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tasks$/);
    expect(sent("web_app_setup_back_button").at(-1)).toEqual({ is_visible: false });
  });

  it("opens the list page when the detail page was the first one (a notification deep link)", () => {
    at(["/tasks/T1/plan/revisions/2"]);
    receive("back_button_pressed");
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tasks\/T1$/);
    receive("back_button_pressed");
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/tasks$/);
  });

  it("leads from a page opened by a startapp link to its parent (KIN-249)", () => {
    const Start = () => {
      const [done, setDone] = useState(false);
      return done ? <Where /> : <StartRedirect target={{ kind: "issue", token: "PAY-4" }} onDone={() => setDone(true)} />;
    };
    render(
      <MemoryRouter>
        <TelegramContext.Provider value={launch}>
          <Start />
        </TelegramContext.Provider>
      </MemoryRouter>,
    );
    expect(screen.getByTestId("where")).toHaveTextContent("/issues/PAY-4");
    receive("back_button_pressed");
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/board$/);
  });

  it("leads from an old link to a machine to the list, not out of the app (KIN-275)", () => {
    const Old = () => (useLocation().pathname.startsWith("/runners/") ? <OldMachineAddress /> : <Where />);
    render(
      <MemoryRouter initialEntries={["/runners/R1"]}>
        <TelegramContext.Provider value={launch}>
          <Old />
        </TelegramContext.Provider>
      </MemoryRouter>,
    );
    expect(screen.getByTestId("where")).toHaveTextContent("/machines/R1");
    receive("back_button_pressed");
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/machines$/);
  });

  it("is hidden on list pages", () => {
    at(["/approvals"]);
    expect(sent("web_app_setup_back_button")).toEqual([{ is_visible: false }]);
    receive("back_button_pressed");
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/approvals$/);
  });

  it("does nothing in a normal browser", () => {
    at(["/tasks/T1"], null);
    expect(postEvent).not.toHaveBeenCalled();
  });
});

// KIN-249: dragging a card down the board must not minimise the Mini App.
describe("Telegram vertical swipes", () => {
  const Board = () => {
    useTelegramNoSwipeClose();
    return null;
  };
  const board = (tg: TelegramLaunch | null) =>
    render(
      <TelegramContext.Provider value={tg}>
        <Board />
      </TelegramContext.Provider>,
    );

  it("are off while the page is open and back on afterwards", () => {
    const { unmount } = board(launch);
    expect(sent("web_app_setup_swipe_behavior")).toEqual([{ allow_vertical_swipe: false }]);
    unmount();
    expect(sent("web_app_setup_swipe_behavior").at(-1)).toEqual({ allow_vertical_swipe: true });
  });

  it("are left alone in a normal browser", () => {
    board(null).unmount();
    expect(postEvent).not.toHaveBeenCalled();
  });
});

function Action(props: MainButtonOptions) {
  useTelegramMainButton(props);
  return null;
}

const action = (props: MainButtonOptions, tg: TelegramLaunch | null = launch) => {
  const ui = (p: MainButtonOptions) => (
    <TelegramContext.Provider value={tg}>
      <Action {...p} />
    </TelegramContext.Provider>
  );
  const r = render(ui(props));
  return { ...r, update: (p: MainButtonOptions) => r.rerender(ui(p)) };
};

describe("Telegram Main button", () => {
  it("carries the page's primary action and runs it when pressed", () => {
    const onClick = vi.fn<() => void>();
    action({ text: "Approve revision 2", onClick });
    expect(sent("web_app_setup_main_button").at(-1)).toEqual({
      is_visible: true,
      is_active: true,
      is_progress_visible: false,
      text: "Approve revision 2",
    });
    receive("main_button_pressed");
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("shows progress and ignores presses while busy or disabled", () => {
    const onClick = vi.fn<() => void>();
    const { update } = action({ text: "Approve", onClick, busy: true });
    expect(sent("web_app_setup_main_button").at(-1)).toMatchObject({ is_active: false, is_progress_visible: true });
    receive("main_button_pressed");
    update({ text: "Approve", onClick, disabled: true });
    expect(sent("web_app_setup_main_button").at(-1)).toMatchObject({ is_active: false, is_progress_visible: false });
    receive("main_button_pressed");
    expect(onClick).not.toHaveBeenCalled();
  });

  // KIN-271: the app's tab bar sits at the same edge (styles/tab-bar.css hides it by this attribute).
  it("marks the document while it is shown", () => {
    const root = document.documentElement;
    const { update, unmount } = action({ text: "Approve", onClick: () => {} });
    expect(root).toHaveAttribute("data-tg-main-button");
    update({ text: "Approve", onClick: () => {}, hidden: true });
    expect(root).not.toHaveAttribute("data-tg-main-button");
    update({ text: "Approve", onClick: () => {} });
    expect(root).toHaveAttribute("data-tg-main-button");
    unmount();
    expect(root).not.toHaveAttribute("data-tg-main-button");
  });

  it("is hidden when the action goes away", () => {
    const onClick = vi.fn<() => void>();
    const { update, unmount } = action({ text: "Approve", onClick });
    update({ text: "Approve", onClick, hidden: true });
    expect(sent("web_app_setup_main_button").at(-1)).toEqual({ is_visible: false });
    update({ text: "Approve", onClick });
    unmount();
    expect(sent("web_app_setup_main_button").at(-1)).toEqual({ is_visible: false });
    receive("main_button_pressed");
    expect(onClick).not.toHaveBeenCalled();
  });

  it("does nothing in a normal browser", () => {
    action({ text: "Approve", onClick: vi.fn<() => void>() }, null);
    expect(postEvent).not.toHaveBeenCalled();
  });
});

describe("Telegram safe areas", () => {
  it("asks for the safe areas and exposes them as CSS variables", () => {
    const root = document.documentElement;
    const stop = followSafeArea(root);
    expect(sent("web_app_request_safe_area")).toHaveLength(1);
    expect(sent("web_app_request_content_safe_area")).toHaveLength(1);
    receive("safe_area_changed", { top: 47, bottom: 34, left: 0, right: 0 });
    receive("content_safe_area_changed", { top: 56, bottom: 0, left: 0, right: 0 });
    expect(root.style.getPropertyValue("--tg-safe-area-inset-top")).toBe("47px");
    expect(root.style.getPropertyValue("--tg-safe-area-inset-bottom")).toBe("34px");
    expect(root.style.getPropertyValue("--tg-content-safe-area-inset-top")).toBe("56px");
    // Only finite, non-negative numbers are taken.
    receive("safe_area_changed", { top: "1px;color:red", bottom: -4, left: 1e9, right: 3 });
    expect(root.style.getPropertyValue("--tg-safe-area-inset-top")).toBe("47px");
    expect(root.style.getPropertyValue("--tg-safe-area-inset-bottom")).toBe("34px");
    expect(root.style.getPropertyValue("--tg-safe-area-inset-right")).toBe("3px");
    stop();
    receive("safe_area_changed", { top: 10, bottom: 0, left: 0, right: 0 });
    expect(root.style.getPropertyValue("--tg-safe-area-inset-top")).toBe("47px");
  });
});
