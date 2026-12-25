import {cleanup, fireEvent, render, screen, within} from "@testing-library/svelte";
import {afterEach, expect, test, vi} from "vitest";
import {type Look, look} from "../api";
import Preview from "../Preview.svelte";

vi.mock("../api", () => ({
  help: vi.fn(),
  onchange: (fn: () => void) => {
    fn();
    return () => undefined;
  },
  about: vi.fn(async () => ({
    revision: 1,
    name: "flux-ui",
    version: "0.1.0",
    problems: [{file: "ui/a.yaml", line: 3, column: 5, message: "an unused fragment", severity: "warning"}],
    templates: [
      {template: "detailTab/tab", slot: "detailTab", label: "Flux", subjects: ["case failing", "Pod a/b"]},
      {template: "page/all", slot: "page", label: "All", subjects: []},
    ],
    states: ["loading", "readOnly"],
  })),
  around: vi.fn(async () => ({place: {context: "k1"}, objects: {}})),
  rows: vi.fn(async () => []),
  look: vi.fn(async (l: Look) => ({
    model: {
      model: "model/1.0",
      slot: "detailTab",
      template: "tab",
      blocks: [
        {t: "text", k: "0", text: `${l.subject} ${l.state}`},
        {
          t: "actions",
          k: "1",
          actions: [
            {t: "action", k: "1:suspend", id: "suspend", label: "Suspend", kind: "patch", mutates: true, confirm: {title: "Suspend it?"}},
            {t: "action", k: "1:more", id: "more", label: "More", kind: "dialog", mutates: false, dialog: "more"},
          ],
        },
      ],
    },
    now: "2026-12-20T12:00:00Z",
    outline: "the outline",
    failed: [],
  })),
  would: vi.fn(async () => ({key: "1:suspend", label: "Suspend", kind: "patch", effect: {patch: {body: {spec: {suspend: true}}}}})),
}));

const SUSPENDS = /"suspend": true/;
const ALL = /All/;
const NOTHING = /There is nothing to show it for/;

afterEach(cleanup);

test("a template is drawn for what is chosen, and a click says what it would do", async () => {
  render(Preview);
  expect(await screen.findByText("case failing")).toBeTruthy();
  expect(screen.getByText("ui/a.yaml:3:5")).toBeTruthy();
  await fireEvent.click(screen.getByRole("button", {name: "Loading"}));
  expect(await screen.findByText("case failing loading")).toBeTruthy();

  await fireEvent.click(await screen.findByRole("button", {name: "Suspend"}));
  const yes = within(await screen.findByRole("alertdialog")).getByRole("button", {name: "Change"});
  await vi.waitFor(() => expect(yes.getAttribute("aria-disabled")).not.toBe("true"));
  await fireEvent.click(yes);
  const actions = screen.getByRole("region", {name: "Actions"});
  expect((await within(actions).findByText(SUSPENDS)).textContent).toContain("spec");

  await fireEvent.click(screen.getByRole("button", {name: "More"}));
  await vi.waitFor(() => expect(look).toHaveBeenLastCalledWith(expect.objectContaining({dialog: "more", state: "loading"})));

  await fireEvent.click(screen.getByRole("button", {name: ALL}));
  expect(await screen.findByText(NOTHING)).toBeTruthy();
});

test("a tab that a case opens is the one that is shown", async () => {
  const tabs = (open: string) => ({
    model: {
      model: "model/1.0",
      slot: "detailTab",
      template: "tab",
      blocks: [{t: "tabs", k: "0", tabs: ["a", "b"].map((id) => ({id, label: id, ...(id === open && {blocks: [{t: "text", k: `0/${id}.0`, text: `in ${id}`}]})}))}],
    },
    now: "2026-12-20T12:00:00Z",
    outline: "",
    tabs: {0: open},
    failed: [],
  });
  vi.mocked(look).mockClear();
  vi.mocked(look).mockImplementation(async (l) => tabs(l.tabs?.["0"] ?? "b") as never);
  render(Preview);
  expect(await screen.findByText("in b")).toBeTruthy();
  expect(screen.getByRole("tab", {name: "b"}).getAttribute("aria-selected")).toBe("true");
  expect(look).toHaveBeenCalledTimes(1);
  await fireEvent.click(screen.getByRole("tab", {name: "a"}));
  expect(await screen.findByText("in a")).toBeTruthy();
});
