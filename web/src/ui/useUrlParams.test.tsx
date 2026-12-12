import { useRef } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { BrowserRouter, Link, MemoryRouter, useNavigate } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { useUrlParams } from "./useUrlParams";

// KIN-300: the router renders a new address in a transition, so a second change can come before the first is rendered.
function Filters() {
  const [params, change] = useUrlParams();
  const navigate = useNavigate();
  const first = useRef(change); // a timer's: kept from an earlier drawing
  const set = (k: string, v: string) => change((p) => (v ? p.set(k, v) : p.delete(k)));
  return (
    <>
      <output>{params.toString()}</output>
      <button onClick={() => set("mine", "")}>all</button>
      <button onClick={() => set("kind", "dependency")}>kind</button>
      <button onClick={() => set("sort", "impact")}>sort</button>
      <button onClick={() => first.current((p) => p.set("q", "login"))}>delayed search</button>
      <button onClick={() => void navigate(-1)}>back</button>
      <Link to="/?mine=1&who=user">elsewhere</Link>
    </>
  );
}

const click = (name: string) => fireEvent.click(screen.getByText(name));
const shown = () => screen.getByRole("status").textContent;

describe("useUrlParams", () => {
  afterEach(() => window.history.replaceState(null, "", "/"));

  it("keeps every change made before the page is drawn again", () => {
    window.history.replaceState(null, "", "/?mine=1");
    render(<BrowserRouter><Filters /></BrowserRouter>);
    act(() => {
      click("all");
      click("kind");
      click("sort");
    });
    expect(shown()).toBe("kind=dependency&sort=impact");
    expect(window.location.search).toBe("?kind=dependency&sort=impact");
  });

  it("keeps the other filters when a change comes from an earlier drawing", () => {
    render(<MemoryRouter initialEntries={["/?mine=1"]}><Filters /></MemoryRouter>);
    act(() => click("kind"));
    act(() => click("delayed search"));
    expect(shown()).toBe("mine=1&kind=dependency&q=login");
  });

  it("starts from the address shown after another navigation", () => {
    render(<MemoryRouter initialEntries={["/?mine=1", "/?mine=1&kind=x"]}><Filters /></MemoryRouter>);
    act(() => click("all"));
    expect(shown()).toBe("kind=x");
    act(() => click("back"));
    act(() => click("sort"));
    expect(shown()).toBe("mine=1&sort=impact");
    act(() => click("elsewhere"));
    act(() => click("kind"));
    expect(shown()).toBe("mine=1&who=user&kind=dependency");
  });

  it("forgets a change that another navigation overtook", () => {
    render(<MemoryRouter initialEntries={["/?mine=1"]}><Filters /></MemoryRouter>);
    act(() => {
      click("kind");
      click("elsewhere");
    });
    act(() => click("sort"));
    expect(shown()).toBe("mine=1&who=user&sort=impact");
  });
});
