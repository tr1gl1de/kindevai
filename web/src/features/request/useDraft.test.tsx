import { act, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { useRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TextArea } from "../../ui/Input";
import { renderWithI18n } from "../../test/render";
import { DraftNotice } from "./DraftNotice";
import { forgetDrafts, kept, SIGNED_OUT, tab, TAIL, tidyDrafts } from "./forget";
import { readText, writeText } from "./textDrafts";
import { useDraft } from "./useDraft";

const PLACE = "u1/chat/task/t1";

/** A reload: what the page held is gone, what is on the device stays. */
const reload = () => kept.clear();
const at = (place: string, tabId: string) => `${TAIL}${place}#${tabId}`;
const read = (key: string) => (JSON.parse(localStorage.getItem(key) ?? "null") as { value: { text: string; requestKey?: string; sent?: string } } | null)?.value;
/** This tab's words on the device. */
const onDevice = (place = PLACE) => read(at(place, tab))?.text;
/** What another tab of this browser has on the device. */
const otherTab = (text: string, { place = PLACE, id = "other", ago = 0, ...rest }: { place?: string; id?: string; ago?: number; requestKey?: string; sent?: string } = {}) =>
  localStorage.setItem(at(place, id), JSON.stringify({ at: Date.now() - ago, value: { text, ...rest } }));
/** The browser tells a tab that another one changed an entry. */
const heard = (key: string, newValue: string | null) => act(() => void window.dispatchEvent(new StorageEvent("storage", { key, newValue })));
const words = () => Object.keys(localStorage).filter((k) => k.startsWith(TAIL)).map((k) => read(k)!.text).sort();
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

afterEach(() => {
  vi.useRealTimers();
  heard(SIGNED_OUT, null);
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
    const on = (place?: string) => <I18nextProvider i18n={view.i18n}><Field place={place} /></I18nextProvider>;
    await user.type(field(), "for task one");
    view.rerender(on("u1/chat/task/t2"));
    expect(field()).toHaveValue("");
    view.rerender(on("u2/chat/task/t1"));
    expect(field()).toHaveValue("");
    view.rerender(on());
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
    const stamp = () => (JSON.parse(localStorage.getItem(at(PLACE, tab))!) as { at: number }).at;
    const first = stamp();
    vi.setSystemTime(first - 60_000);
    writeText(PLACE, { text: "ab" });
    expect(stamp()).toBeGreaterThanOrEqual(first);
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

  it("shows the words of this tab: no other tab fills, clears or rewrites them", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Field />);
    otherTab("theirs");
    heard(at(PLACE, "other"), localStorage.getItem(at(PLACE, "other")));
    expect(field()).toHaveValue(""); // not filled
    await user.type(field(), "mine");
    otherTab("theirs, changed");
    heard(at(PLACE, "other"), localStorage.getItem(at(PLACE, "other")));
    expect(field()).toHaveValue("mine"); // not rewritten
    localStorage.clear(); // sent there, expired or pushed out
    heard(at(PLACE, "other"), null);
    heard(at(PLACE, tab), null);
    expect(field()).toHaveValue("mine"); // not cleared
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("takes this tab's words first, else the newest of the place, and leaves the other tab's where they are", async () => {
    otherTab("older", { id: "a", ago: 5_000 });
    otherTab("newest", { id: "b" });
    const user = userEvent.setup();
    const first = await renderWithI18n(<Field />);
    expect(field()).toHaveValue("newest");
    await user.type(field(), " and mine");
    expect(words()).toEqual(["newest", "newest and mine", "older"]);
    first.unmount();
    otherTab("newer than mine", { id: "c", ago: -5_000 });
    await renderWithI18n(<Field />);
    expect(field()).toHaveValue("newest and mine");
  });

  it("takes the used key over with the words, so that a retry is not a second message (KIN-397)", () => {
    otherTab("asked", { requestKey: "k".repeat(32), sent: "asked" });
    const { result } = renderHook(() => useDraft(PLACE));
    expect(read(at(PLACE, tab))).toMatchObject({ text: "asked", requestKey: "k".repeat(32) });
    expect(result.current.requestKey("asked")).toBe("k".repeat(32));
  });

  it("does not bring taken over words back after they were edited and sent", () => {
    otherTab("abc", { ago: 1_000 });
    const source = localStorage.getItem(at(PLACE, "other"))!;
    const first = renderHook(() => useDraft(PLACE));
    // The source stays as it was, only marked.
    expect(JSON.parse(localStorage.getItem(at(PLACE, "other"))!)).toEqual({ ...JSON.parse(source), taken: true });
    act(() => first.result.current.setText("abc def"));
    act(() => first.result.current.delivered("abc def"));
    first.unmount();
    expect(renderHook(() => useDraft(PLACE)).result.current.text).toBe("");
  });

  it("leaves the source alone while its copy is not on the device, and its own tab still reads it", () => {
    otherTab("abc");
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    renderHook(() => useDraft(PLACE));
    full.mockRestore();
    expect(JSON.parse(localStorage.getItem(at(PLACE, "other"))!)).not.toHaveProperty("taken");
    kept.clear();
    localStorage.setItem(at(PLACE, tab), JSON.stringify({ at: Date.now(), taken: true, value: { text: "mine" } }));
    expect(renderHook(() => useDraft(PLACE)).result.current.text).toBe("mine");
  });

  it("sends the same words under the same key after another tab has confirmed them, but not the next time", () => {
    otherTab("ping", { requestKey: "k".repeat(32), sent: "ping" });
    const { result } = renderHook(() => useDraft(PLACE));
    localStorage.clear(); // the other tab was answered, and took every copy of the words with it
    expect(result.current.requestKey("ping")).toBe("k".repeat(32));
    act(() => result.current.delivered("ping"));
    act(() => result.current.setText("ping"));
    let next = "";
    act(() => void (next = result.current.requestKey("ping")));
    expect(next).not.toBe("k".repeat(32));
    act(() => result.current.discard());
    act(() => result.current.setText("ping"));
    expect(result.current.requestKey("ping")).not.toBe(next);
  });

  it("takes a confirmed key away from other entries that carry it", () => {
    const { result } = renderHook(() => useDraft(PLACE));
    act(() => result.current.setText("abc"));
    let key = "";
    act(() => void (key = result.current.requestKey("abc")));
    otherTab("abc def", { requestKey: key, sent: "abc" });
    act(() => result.current.delivered("abc"));
    expect(read(at(PLACE, "other"))).toEqual({ text: "abc def" });
  });

  it("learns of a sign-out that happened while the page was away", () => {
    tidyDrafts("u1");
    const { result } = renderHook(() => useDraft(PLACE));
    const back = () => act(() => void window.dispatchEvent(Object.assign(new Event("pageshow"), { persisted: true })));
    localStorage.setItem("kindevai.owner", "u2"); // no event reaches a page in the back-forward cache
    back();
    act(() => result.current.setText("after"));
    expect(words()).toEqual([]);
    tidyDrafts("u1");
    const fresh = renderHook(() => useDraft("u1/chat/task/t2"));
    localStorage.setItem(SIGNED_OUT, "1");
    back();
    act(() => fresh.result.current.setText("after"));
    expect(words()).toEqual([]);
  });

  it("takes sent or discarded words from every tab, and only exactly them", () => {
    otherTab("send me", { id: "a" });
    otherTab("send me too", { id: "b" });
    const { result } = renderHook(() => useDraft(PLACE));
    act(() => result.current.setText("send me"));
    act(() => result.current.delivered("send me"));
    expect(words()).toEqual(["send me too"]);
  });

  it("keeps the own key and words of each of two tabs that send different words at once", () => {
    const { result } = renderHook(() => useDraft(PLACE));
    act(() => result.current.setText("from here"));
    let key = "";
    act(() => void (key = result.current.requestKey("from here")));
    otherTab("from there", { requestKey: "k".repeat(32), sent: "from there" });
    expect(read(at(PLACE, tab))).toMatchObject({ text: "from here", requestKey: key });
    expect(read(at(PLACE, "other"))).toMatchObject({ text: "from there", requestKey: "k".repeat(32) });
    act(() => result.current.delivered("from here"));
    expect(words()).toEqual(["from there"]);
  });

  it("does not let what a key was made for carry a secret or too long a text to the device", () => {
    const secret = `ghp_${"a".repeat(36)}`;
    for (const sent of [JSON.stringify([secret, []]), "x".repeat(50_000)]) {
      const { result, unmount } = renderHook(() => useDraft(PLACE));
      act(() => result.current.setText("harmless"));
      let key = "";
      act(() => void (key = result.current.requestKey(sent)));
      expect(JSON.stringify(localStorage)).not.toContain(sent.slice(2, 40));
      expect(JSON.stringify(localStorage)).not.toContain(key);
      expect(result.current.requestKey(sent)).toBe(key); // while the page lives
      unmount();
      forgetDrafts();
    }
  });

  it("writes nothing after a sign-out in another tab, on any path, until somebody signs in again", async () => {
    const view = renderHook(() => useDraft(PLACE));
    act(() => view.result.current.setText("before"));
    localStorage.clear(); // the other tab's sign-out
    heard(SIGNED_OUT, "1");
    act(() => view.result.current.setText("after"));
    act(() => void view.result.current.requestKey("after"));
    act(() => view.result.current.delivered("something"));
    const opened = renderHook(() => useDraft("u1/chat/task/t2")); // still shown as signed in
    act(() => opened.result.current.setText("after, elsewhere"));
    expect(words()).toEqual([]);
    heard(SIGNED_OUT, null);
    act(() => view.result.current.setText("a field from before the sign-out stays silent"));
    expect(words()).toEqual([]);
    const fresh = renderHook(() => useDraft("u1/chat/task/t3"));
    act(() => fresh.result.current.setText("signed in again"));
    expect(words()).toEqual(["signed in again"]);
  });

  it("is neither closed nor opened by what another tab's session probe noted for the sign-in screens", () => {
    const { result } = renderHook(() => useDraft(PLACE));
    heard("kindevai.signed-out", "1");
    act(() => result.current.setText("still mine"));
    expect(words()).toEqual(["still mine"]);
    localStorage.clear();
    heard(SIGNED_OUT, "1");
    heard("kindevai.signed-out", null);
    act(() => result.current.setText("after a sign-out"));
    expect(words()).toEqual([]);
  });

  it("writes nothing after another person signed in, in another tab", () => {
    tidyDrafts("u1");
    const { result } = renderHook(() => useDraft(PLACE));
    act(() => result.current.setText("mine"));
    localStorage.clear(); // their tab removes what is not theirs
    heard("kindevai.owner", "u2");
    act(() => result.current.setText("mine, more"));
    expect(words()).toEqual([]);
    heard("kindevai.owner", "u1");
  });

  it("writes nothing from a field opened before a sign-out it was not yet typed in", () => {
    const { result } = renderHook(() => useDraft(PLACE));
    forgetDrafts();
    act(() => result.current.setText("after"));
    expect(words()).toEqual([]);
  });

  it("removes every entry of another person once the person is known", () => {
    otherTab("mine");
    otherTab("theirs", { place: "u2/chat/task/t1" });
    kept.set("u2/chat/task/t9", { at: Date.now(), value: { text: "in memory" } });
    tidyDrafts("u1");
    expect(words()).toEqual(["mine"]);
    expect(kept.has("u2/chat/task/t9")).toBe(false);
  });

  it("gives a duplicated tab its own name, and a reloaded one the same", async () => {
    sessionStorage.removeItem("kindevai.tab");
    vi.resetModules();
    const original = await import("./forget");
    vi.resetModules();
    const duplicate = await import("./forget"); // copies sessionStorage while the original lives
    expect(duplicate.tab).not.toBe(original.tab);
    window.dispatchEvent(new Event("pagehide"));
    vi.resetModules();
    const reloaded = await import("./forget");
    expect([original.tab, duplicate.tab]).toContain(reloaded.tab);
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
