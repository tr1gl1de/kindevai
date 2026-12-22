import { act, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { useRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TextArea } from "../../ui/Input";
import { renderWithI18n } from "../../test/render";
import { DraftNotice } from "./DraftNotice";
import { forgetDrafts, kept, TAIL, tidyDrafts } from "./forget";
import { readText, writeText } from "./textDrafts";
import { useDraft } from "./useDraft";

const PLACE = "u1/chat/task/t1";
const KEY = TAIL + PLACE;

/** A reload: what the page held is gone, what is on the device stays. */
const reload = () => kept.clear();
const onDevice = (place = PLACE) => (JSON.parse(localStorage.getItem(TAIL + place) ?? "null") as { value: { text: string } } | null)?.value.text;
function Field({ place = PLACE, name = "words" }: { place?: string; name?: string }) {
  const draft = useDraft(place);
  const box = useRef<HTMLTextAreaElement>(null);
  return (
    <>
      <DraftNotice draft={draft} onDiscard={() => box.current?.focus()} />
      <TextArea ref={box} aria-label={name} value={draft.text} onChange={(e) => draft.setText(e.target.value)} />
    </>
  );
}
const field = () => screen.getByRole("textbox", { name: "words" });
/** What another tab of this browser does to the entry, and how this one hears of it. */
const otherTab = (text: string | undefined, place = PLACE) =>
  act(() => {
    const oldValue = localStorage.getItem(TAIL + place);
    if (text === undefined) localStorage.removeItem(TAIL + place);
    else localStorage.setItem(TAIL + place, JSON.stringify({ at: Date.now(), value: { text } }));
    window.dispatchEvent(new StorageEvent("storage", { key: TAIL + place, oldValue, newValue: localStorage.getItem(TAIL + place) }));
  });

afterEach(() => {
  vi.useRealTimers();
  forgetDrafts();
});

describe("a draft (KIN-580)", () => {
  it("is on the device as soon as it is typed, and there again after a reload, said to be restored", async () => {
    const user = userEvent.setup();
    const first = await renderWithI18n(<Field />);
    await user.type(field(), "half a question");
    expect(onDevice()).toBe("half a question");
    expect(screen.queryByText("Draft restored")).not.toBeInTheDocument();
    first.unmount();
    reload();
    await renderWithI18n(<Field />);
    expect(field()).toHaveValue("half a question");
    expect(screen.getByText("Draft restored")).toBeInTheDocument();
  });

  it("says it was restored also when the page still held it, into a region that was there before", async () => {
    writeText(PLACE, { text: "from before" });
    await renderWithI18n(<Field />);
    expect(screen.getByText("Draft restored").closest("[aria-live]")).not.toBeNull();
  });

  it("is deleted by one button, on the device too", async () => {
    writeText(PLACE, { text: "old words" });
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.click(screen.getByRole("button", { name: "Delete draft" }));
    expect(field()).toHaveValue("");
    expect(field()).toHaveFocus();
    expect(onDevice()).toBeUndefined();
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
    writeText(PLACE, { text: "old" });
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field place="" />);
    await user.type(field(), "new");
    view.rerender(<I18nextProvider i18n={view.i18n}><Field /></I18nextProvider>);
    expect(field()).toHaveValue("new");
  });

  it("is not written after the drafts were forgotten (sign-out)", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "private");
    forgetDrafts();
    await user.type(field(), " more");
    expect(onDevice()).toBeUndefined();
  });

  it.each([
    "ghp_" + "a1B2".repeat(9),
    "my key is sk-ant-" + "x9".repeat(20),
    "-----BEGIN OPENSSH PRIVATE KEY-----\nabc",
    "123456789:" + "A".repeat(35),
    "glpat-" + "a1".repeat(10),
    "npm_" + "a".repeat(36),
    "sk_live_" + "a".repeat(24),
    "AWS_SECRET_ACCESS_KEY=" + "w".repeat(40),
    "Password: hunter2hunter2",
  ])("does not write a secret to the device, and says so (%#)", async (secret) => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.click(field());
    await user.paste(secret);
    expect(screen.getByText(/this text is not stored/)).toBeInTheDocument();
    expect(onDevice()).toBeUndefined();
    expect(readText(PLACE)?.text).toBe(secret); // while the page lives
  });

  it("takes an earlier copy off the device once the text holds a secret", () => {
    writeText(PLACE, { text: "token:" });
    writeText(PLACE, { text: "token: ghp_" + "a".repeat(36) });
    expect(onDevice()).toBeUndefined();
  });

  it("does not store a text that is too long, and says so", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.click(field());
    await user.paste("a".repeat(20_001));
    expect(screen.getByText(/too long to be stored/)).toBeInTheDocument();
    expect(onDevice()).toBeUndefined();
  });

  it("keeps at most 50 drafts, the newest ones", () => {
    vi.useFakeTimers({ now: Date.now() });
    for (let i = 0; i < 53; i++) {
      vi.advanceTimersByTime(1);
      writeText(`u1/chat/task/${i}`, { text: `n${i}` });
    }
    expect(onDevice("u1/chat/task/2")).toBeUndefined();
    expect(onDevice("u1/chat/task/3")).toBe("n3");
    expect(onDevice("u1/chat/task/52")).toBe("n52");
  });

  it("drops what is older than a day when the app starts", () => {
    vi.useFakeTimers({ now: Date.now() });
    writeText("u1/chat/task/old", { text: "old" });
    vi.advanceTimersByTime(23 * 60 * 60 * 1000);
    writeText(PLACE, { text: "newer" });
    vi.advanceTimersByTime(2 * 60 * 60 * 1000);
    tidyDrafts("u1");
    expect(onDevice("u1/chat/task/old")).toBeUndefined();
    expect(onDevice()).toBe("newer");
  });

  it("never dates newer words before older ones, also with the clock set back", () => {
    vi.useFakeTimers({ now: Date.now() });
    writeText(PLACE, { text: "a" });
    const at = () => (JSON.parse(localStorage.getItem(KEY)!) as { at: number }).at;
    const first = at();
    vi.setSystemTime(first - 60_000);
    writeText(PLACE, { text: "ab" });
    expect(at()).toBeGreaterThanOrEqual(first);
  });

  it("lives as long as the page where the device keeps nothing", async () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    const user = userEvent.setup();
    const view = await renderWithI18n(<Field />);
    await user.type(field(), "still here");
    view.unmount();
    await renderWithI18n(<Field />);
    expect(field()).toHaveValue("still here");
    setItem.mockRestore();
  });

  it("follows another tab while nothing was typed here, also when it sends", async () => {
    await renderWithI18n(<Field />);
    otherTab("from the other tab");
    expect(field()).toHaveValue("from the other tab");
    otherTab(undefined);
    expect(field()).toHaveValue("");
    expect(onDevice()).toBeUndefined();
  });

  it("is not replaced by another tab's words: the person is told and chooses", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "mine");
    otherTab("theirs");
    expect(field()).toHaveValue("mine");
    expect(screen.getByText("Another tab has different words here.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Use them" }));
    expect(field()).toHaveValue("theirs");
    expect(screen.queryByText("Another tab has different words here.")).not.toBeInTheDocument();
  });

  it("keeps its copy on the device when another tab sends its own words", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "mine, not sent");
    otherTab("theirs");
    otherTab(undefined); // the other tab sent "theirs"
    expect(field()).toHaveValue("mine, not sent");
    expect(onDevice()).toBe("mine, not sent");
  });

  it("goes in this tab too when the other one sends the same words, or a longer version of them", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    await user.type(field(), "the plan");
    otherTab("the plan, and more"); // followed: it continues these words
    otherTab(undefined);
    expect(field()).toHaveValue("");
    expect(onDevice()).toBeUndefined();
  });

  it("sending or discarding leaves another tab's words on the device", async () => {
    const user = userEvent.setup();
    const { result } = renderHook(() => useDraft(PLACE));
    act(() => result.current.setText("first"));
    otherTab("second, typed elsewhere");
    act(() => result.current.delivered("first"));
    expect(result.current.text).toBe("");
    expect(onDevice()).toBe("second, typed elsewhere");
    await user.tab();
  });

  it("goes from a field that was opened again while its send was out", async () => {
    const sender = renderHook(() => useDraft(PLACE));
    act(() => sender.result.current.setText("send me"));
    const { delivered } = sender.result.current;
    sender.unmount();
    const again = renderHook(() => useDraft(PLACE));
    act(() => delivered("send me"));
    expect(again.result.current.text).toBe("");
    expect(onDevice()).toBeUndefined();
  });

  it("keeps the words typed right after a send, whatever answers late", () => {
    const { result } = renderHook(() => useDraft(PLACE));
    act(() => result.current.setText("one"));
    const { delivered } = result.current;
    act(() => delivered("one"));
    act(() => result.current.setText("two"));
    act(() => delivered("one")); // a late, repeated answer
    expect(result.current.text).toBe("two");
    expect(onDevice()).toBe("two");
  });

  it("asks Telegram to confirm closing while a draft has words", async () => {
    const post = vi.fn<(type: string, data: string) => void>();
    Object.assign(window, { TelegramWebviewProxy: { postEvent: post } });
    const { result, unmount } = renderHook(() => useDraft(PLACE));
    const needs = () => post.mock.calls.filter(([type]) => type === "web_app_setup_closing_behavior").map(([, data]) => (JSON.parse(data) as { need_confirmation: boolean }).need_confirmation);
    expect(needs()).toEqual([]);
    act(() => result.current.setText("a"));
    act(() => result.current.setText("ab"));
    expect(needs()).toEqual([true]);
    act(() => result.current.setText(""));
    expect(needs()).toEqual([true, false]);
    unmount();
    delete (window as { TelegramWebviewProxy?: unknown }).TelegramWebviewProxy;
  });

  it("keeps one request key for the same words through a reload, and a new one once they were taken", () => {
    const first = renderHook(() => useDraft(PLACE));
    act(() => first.result.current.setText("ask this"));
    let key = "";
    act(() => void (key = first.result.current.requestKey("ask this")));
    first.unmount();
    reload(); // before the answer came
    const second = renderHook(() => useDraft(PLACE));
    expect(second.result.current.requestKey("ask this")).toBe(key);
    act(() => second.result.current.setText("ask this and more"));
    act(() => second.result.current.delivered("ask this"));
    expect(second.result.current.requestKey("ask this")).not.toBe(key);
  });
});
