import "fake-indexeddb/auto";
import { act, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { useRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TextArea } from "../../ui/Input";
import { renderWithI18n } from "../../test/render";
import { DraftNotice } from "./DraftNotice";
import { loadDraft, saveText } from "./drafts";
import { forgetDrafts, kept, session } from "./forget";
import { useDraft } from "./useDraft";

const PLACE = "u1/chat/task/t1";

/** A reload: what the page held is gone, what is on the device stays. */
const reload = () => kept.clear();
const hide = () => act(() => void window.dispatchEvent(new Event("pagehide")));
const stored = async (place = PLACE) => {
  await loadDraft(place); // what was asked to be written is written first
  kept.delete(place);
  return (await loadDraft(place))?.text;
};
function Field({ place = PLACE }: { place?: string }) {
  const draft = useDraft(place);
  const box = useRef<HTMLTextAreaElement>(null);
  return (
    <>
      <DraftNotice draft={draft} onDiscard={() => box.current?.focus()} />
      <TextArea ref={box} aria-label="words" value={draft.text} onChange={(e) => draft.setText(e.target.value)} />
    </>
  );
}
const field = () => screen.getByRole("textbox", { name: "words" });
/** What another tab of this browser says it has saved. */
const otherTab = async (text: string, place = PLACE) => {
  const channel = new BroadcastChannel("kindevai.drafts");
  await act(async () => {
    channel.postMessage({ key: place, value: { title: "", text } });
    await new Promise((r) => setTimeout(r, 30));
  });
  channel.close();
};

afterEach(() => forgetDrafts());

describe("a draft (KIN-580)", () => {
  it("is there again after the field was taken down, and after a reload, said to be restored", async () => {
    const user = userEvent.setup();
    const first = await renderWithI18n(<Field />);
    await user.type(field(), "half a question");
    expect(screen.queryByText("A draft from this device was restored.")).not.toBeInTheDocument();
    first.unmount();
    reload();
    await renderWithI18n(<Field />);
    await waitFor(() => expect(field()).toHaveValue("half a question"));
    expect(screen.getByText("A draft from this device was restored.")).toBeInTheDocument();
  });

  it("is written when the tab is hidden or closed, without waiting", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "closing now");
    hide();
    expect(await stored()).toBe("closing now");
  });

  it("survives a reload that does not wait for the database", async () => {
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field />);
    await user.type(field(), "no time to spare");
    hide();
    // Read before the database has had a turn: what is there now is what a page left at once keeps.
    expect(localStorage.getItem(`kindevai.drafts/${PLACE}`)).toContain("no time to spare");
    view.unmount();
    await loadDraft(PLACE);
    reload();
    await renderWithI18n(<Field />);
    await waitFor(() => expect(field()).toHaveValue("no time to spare"));
  });

  it("leaves no words in localStorage once the database has them, or after sign-out", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "abc");
    hide();
    await stored();
    expect(localStorage.getItem(`kindevai.drafts/${PLACE}`)).toBeNull();
    await user.type(field(), "d");
    hide();
    forgetDrafts();
    expect(Object.keys(localStorage).filter((k) => k.startsWith("kindevai.drafts"))).toEqual([]);
  });

  it("is discarded by one button, on the device too", async () => {
    await saveText(PLACE, { title: "", text: "old words" }, session());
    reload();
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.click(await screen.findByRole("button", { name: "Discard draft" }));
    expect(field()).toHaveValue("");
    expect(field()).toHaveFocus();
    expect(await stored()).toBeUndefined();
  });

  it("belongs to its person and its place", async () => {
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field />);
    const at = (place?: string) => <I18nextProvider i18n={view.i18n}><Field place={place} /></I18nextProvider>;
    await user.type(field(), "for task one");
    view.rerender(at("u1/chat/task/t2"));
    expect(field()).toHaveValue("");
    view.rerender(at("u2/chat/task/t1"));
    expect(field()).toHaveValue("");
    view.rerender(at());
    expect(field()).toHaveValue("for task one");
  });

  it("keeps what was typed before the person is known, and does not let an old draft replace it", async () => {
    await saveText(PLACE, { title: "", text: "old" }, session());
    reload();
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field place="" />);
    const at = () => <I18nextProvider i18n={view.i18n}><Field /></I18nextProvider>;
    await user.type(field(), "new");
    view.rerender(at());
    await new Promise((r) => setTimeout(r, 50));
    expect(field()).toHaveValue("new");
  });

  it("is not written after the drafts were forgotten (sign-out)", async () => {
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field />);
    await user.type(field(), "private");
    forgetDrafts();
    view.unmount();
    expect(await stored()).toBeUndefined();
  });

  it("is not written back by a save that was under way at sign-out", async () => {
    const saved = saveText(PLACE, { title: "", text: "private" }, session());
    await Promise.resolve();
    await Promise.resolve();
    forgetDrafts();
    await saved;
    expect(await stored()).toBeUndefined();
  });

  it.each([
    "ghp_" + "a1B2".repeat(9),
    "my key is sk-ant-" + "x9".repeat(20),
    "-----BEGIN OPENSSH PRIVATE KEY-----\nabc",
    "123456789:" + "A".repeat(35),
  ])("does not write a secret to the device, and says so (%#)", async (secret) => {
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field />);
    await user.click(field());
    await user.paste(secret);
    expect(screen.getByText(/looks like a key or a token/)).toBeInTheDocument();
    hide();
    view.unmount();
    expect(await stored()).toBeUndefined();
  });

  it("takes an older copy off the device once the text holds a secret", async () => {
    await saveText(PLACE, { title: "", text: "token:" }, session());
    await saveText(PLACE, { title: "", text: "token: ghp_" + "a".repeat(36) }, session());
    expect(await stored()).toBeUndefined();
  });

  it("keeps at most 50 drafts, the newest ones", async () => {
    for (let i = 0; i < 53; i++) await saveText(`u1/chat/task/${i}`, { title: "", text: `n${i}` }, session());
    expect(await stored("u1/chat/task/0")).toBeUndefined();
    expect(await stored("u1/chat/task/2")).toBeUndefined();
    expect(await stored("u1/chat/task/3")).toBe("n3");
    expect(await stored("u1/chat/task/52")).toBe("n52");
  });

  it("lives as long as the page where the device keeps nothing", async () => {
    const open = vi.spyOn(indexedDB, "open").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field />);
    await user.type(field(), "still here");
    hide();
    view.unmount();
    await renderWithI18n(<Field />);
    expect(field()).toHaveValue("still here");
    open.mockRestore();
    setItem.mockRestore();
  });

  it("follows another tab while nothing was typed here", async () => {
    await renderWithI18n(<Field />);
    await otherTab("from the other tab");
    expect(field()).toHaveValue("from the other tab");
    await otherTab("");
    expect(field()).toHaveValue("");
  });

  it("is not replaced by another tab's words: the person is told and chooses", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "mine");
    await otherTab("theirs");
    expect(field()).toHaveValue("mine");
    expect(screen.getByText("Another tab has different words here.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Use them" }));
    expect(field()).toHaveValue("theirs");
    expect(screen.queryByText("Another tab has different words here.")).not.toBeInTheDocument();
  });

  it("asks Telegram to confirm closing while a draft has words", async () => {
    const post = vi.fn<(type: string, data: string) => void>();
    Object.assign(window, { TelegramWebviewProxy: { postEvent: post } });
    const { result, unmount } = renderHook(() => useDraft(PLACE));
    const needs = () => post.mock.calls.filter(([type]) => type === "web_app_setup_closing_behavior").map(([, data]) => (JSON.parse(data as string) as { need_confirmation: boolean }).need_confirmation);
    expect(needs()).toEqual([]);
    act(() => result.current.setText("a"));
    act(() => result.current.setText("ab"));
    expect(needs()).toEqual([true]);
    act(() => result.current.setText(""));
    expect(needs()).toEqual([true, false]);
    unmount();
    delete (window as { TelegramWebviewProxy?: unknown }).TelegramWebviewProxy;
  });

  it("keeps one request key for the same words through a reload", async () => {
    const first = renderHook(() => useDraft(PLACE));
    act(() => first.result.current.setText("ask this"));
    let key = "";
    act(() => void (key = first.result.current.requestKey("ask this")));
    first.unmount();
    await loadDraft(PLACE);
    reload();
    const second = renderHook(() => useDraft(PLACE));
    await waitFor(() => expect(second.result.current.text).toBe("ask this"));
    expect(second.result.current.requestKey("ask this")).toBe(key);
    expect(second.result.current.requestKey("something else")).not.toBe(key);
  });
});
