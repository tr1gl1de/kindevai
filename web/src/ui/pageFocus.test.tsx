// KIN-595: a page's heading takes the focus when the page changes, but never from where the person put it since then.
// Data that arrives late mounts the heading again (skeleton, then the page): that is not a page change.
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { lazy, Suspense, useEffect, useState } from "react";
import { beforeEach, describe, expect, it } from "vitest";
import { renderWithI18n } from "../test/render";
import { PageHeading } from "./feedback";

beforeEach(() => window.history.pushState(null, "", "/start"));

/** A frame that stays (a rail link, a button, the talk field) around a page whose heading comes when `open` is pressed. */
function Frame({ to, later }: { to?: string; later?: boolean }) {
  const [page, setPage] = useState(false);
  return (
    <>
      <a href="#x" onClick={(e) => { e.preventDefault(); if (to) window.history.pushState(null, "", to); setPage(!later); }}>Tasks</a>
      <button type="button" onClick={() => setPage(true)}>Data arrives</button>
      <label>
        Message <textarea />
      </label>
      {page && <PageHeading>Task</PageHeading>}
    </>
  );
}

const field = () => screen.getByRole("textbox", { name: "Message" });
const heading = () => screen.getByRole("heading", { level: 1, name: "Task" });
/** The page's data: it comes on its own, without the person doing anything. */
const arrive = () => act(() => screen.getByRole("button", { name: "Data arrives" }).click());

describe("PageHeading focus", () => {
  it("takes the focus on a page change", async () => {
    await renderWithI18n(<Frame to="/task" />);
    await userEvent.click(screen.getByRole("link", { name: "Tasks" }));
    expect(heading()).toHaveFocus();
  });

  it("leaves a field the person pressed on since the page changed, when the heading comes late", async () => {
    await renderWithI18n(<Frame to="/task" later />);
    await userEvent.click(screen.getByRole("link", { name: "Tasks" }));
    await userEvent.click(field());
    arrive();
    expect(field()).toHaveFocus();
  });

  it("leaves a field the person only typed in since the page changed", async () => {
    await renderWithI18n(<Frame to="/task" later />);
    await userEvent.click(screen.getByRole("link", { name: "Tasks" }));
    act(() => field().focus()); // as a link that asks for the field puts it there
    await userEvent.keyboard("{Enter}");
    arrive();
    expect(field()).toHaveFocus();
  });

  it("leaves a text field that got the focus with no press or key: a screen reader, voice control, a link that asks for it", async () => {
    await renderWithI18n(<Frame to="/task" later />);
    await userEvent.click(screen.getByRole("link", { name: "Tasks" }));
    act(() => field().focus());
    arrive();
    expect(field()).toHaveFocus();
  });

  it("leaves what the person reached with Tab", async () => {
    await renderWithI18n(<Frame to="/task" later />);
    await userEvent.click(screen.getByRole("link", { name: "Tasks" }));
    await userEvent.tab();
    await userEvent.tab();
    arrive();
    expect(field()).toHaveFocus();
  });

  it("takes the focus from a field used on the page before", async () => {
    await renderWithI18n(<Frame later />);
    await userEvent.click(field());
    window.history.pushState(null, "", "/task"); // a redirect, a notification: no press on this page
    arrive();
    expect(heading()).toHaveFocus();
  });

  it("takes the focus after the browser's Back, whatever was used before", async () => {
    await renderWithI18n(<Frame later />);
    await userEvent.click(field());
    act(() => void window.dispatchEvent(new PopStateEvent("popstate")));
    arrive();
    expect(heading()).toHaveFocus();
  });

  it("takes the focus from the link that was pressed, though it stays on the screen", async () => {
    await renderWithI18n(<Frame later />);
    await userEvent.click(screen.getByRole("link", { name: "Tasks" }));
    arrive();
    expect(heading()).toHaveFocus();
  });

  it("leaves a typing person alone when a late part hides the page and shows it again (KIN-606)", async () => {
    let done: () => void = () => {};
    const Late = lazy(() => new Promise<{ default: () => null }>((r) => (done = () => r({ default: () => null }))));
    const more = { press: () => {} };
    function Page() {
      const [late, setLate] = useState(false);
      useEffect(() => {
        more.press = () => setLate(true);
      }, []);
      return (
        <Suspense fallback={<p>Loading</p>}>
          <PageHeading>Task</PageHeading>
          <label>
            Note <textarea />
          </label>
          {late && <Late />}
        </Suspense>
      );
    }
    await renderWithI18n(<Page />);
    const note = screen.getByRole("textbox", { name: "Note" });
    await userEvent.type(note, "half a ");
    act(() => more.press()); // the whole page gives way to the fallback
    expect(screen.getByText("Loading")).toBeInTheDocument();
    await act(async () => done());
    expect(screen.queryByText("Loading")).toBeNull();
    expect(note).toHaveFocus();
    expect(note).toHaveValue("half a ");
  });
});
