import {render, screen, fireEvent, act, cleanup} from "@testing-library/svelte";
import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {Notification, notificationStore} from "@klados/ui";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  notificationStore.notifications = [];
  vi.useRealTimers();
});

const shown = () => screen.queryByText("It failed") !== null;
const pass = (ms: number) =>
  act(() => {
    vi.advanceTimersByTime(ms);
  });

it("a toast stays while its details are open", async () => {
  render(Notification);
  await act(() => notificationStore.error("It failed", "because of this"));
  await fireEvent.click(screen.getByRole("button", {name: "Expand details"}));
  await pass(60_000);
  expect(screen.getByText("because of this")).toBeTruthy();
  await fireEvent.click(screen.getByRole("button", {name: "Collapse details"}));
  await pass(6000);
  expect(shown()).toBe(false);
});

it("a toast stays while the keyboard is in it", async () => {
  render(Notification);
  await act(() => notificationStore.error("It failed"));
  screen.getByRole("button", {name: "Copy"}).focus();
  await pass(60_000);
  expect(shown()).toBe(true);
  await act(() => (document.activeElement as HTMLElement).blur());
  await pass(6000);
  expect(shown()).toBe(false);
});

it("a toast stays under the pointer", async () => {
  render(Notification);
  await act(() => notificationStore.error("It failed"));
  const toast = screen.getByText("It failed").parentElement?.parentElement as HTMLElement;
  toast.dispatchEvent(new Event("pointerenter"));
  await pass(60_000);
  expect(shown()).toBe(true);
  toast.dispatchEvent(new Event("pointerleave"));
  await pass(6000);
  expect(shown()).toBe(false);
});
