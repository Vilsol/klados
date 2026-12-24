import {afterEach, beforeEach, expect, it, vi} from "vitest";
import {fireEvent, render} from "@testing-library/svelte";
import {tick} from "svelte";
import {parseLogLine, VirtualLogViewer} from "@klados/ui";

const lines = (...texts: string[]) => ({lines: texts.map(parseLogLine)});
const frame = async () => {
  await tick();
  await new Promise((resolve) => requestAnimationFrame(resolve));
};

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(1000);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(100);
});
afterEach(() => vi.restoreAllMocks());

it("stays where the user scrolled to, when it was at the end already", async () => {
  const {container, rerender} = render(VirtualLogViewer, {props: lines("a")});
  await frame();
  const log = [...container.querySelectorAll("div")].find((e) => e.scrollTop === 1000) as HTMLDivElement;
  await fireEvent.scroll(log); // that of the jump to the end
  await rerender(lines("a", "b"));
  await frame(); // at the end as before: no event
  log.scrollTop = 300;
  await fireEvent.scroll(log);
  await rerender(lines("a", "b", "c"));
  await frame();
  expect(log.scrollTop).toBe(300);
});
