// KIN-312: React Query tells React about new data in a timer of its own. One that was queued right before a page went away
// still fired, at times after the file had ended and its window was gone: "window is not defined" with every test passed.
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, cleanup, render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { dropNotifications } from "./notifications";

const later = () => new Promise((r) => setTimeout(r, 20));

function setup() {
  const client = new QueryClient();
  client.setQueryData(["name"], "first");
  function Name() {
    const q = useQuery({ queryKey: ["name"], queryFn: () => "first", staleTime: Infinity });
    return <p>{q.data}</p>;
  }
  render(<QueryClientProvider client={client}><Name /></QueryClientProvider>);
  return client;
}

it("tells the page about new data", async () => {
  const client = setup();
  await act(async () => {
    client.setQueryData(["name"], "second");
    await later();
  });
  expect(screen.getByText("second")).toBeInTheDocument();
});

it("leaves nothing to fire once the page is gone", async () => {
  const client = setup();
  client.setQueryData(["name"], "second"); // queued
  cleanup();
  expect(dropNotifications()).toBeGreaterThan(0);
  await later();
  expect(dropNotifications()).toBe(0);
});
