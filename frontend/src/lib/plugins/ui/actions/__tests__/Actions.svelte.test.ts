import {fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import {notificationStore} from "$lib/stores/notification.svelte";
import {Panel} from "../../index";
import type {Action, PanelModel} from "../../model";
import type {ActionHost, ActionResult} from "../host";

const action = (id: string, over: Partial<Action> = {}): Action => ({t: "action", k: `0:${id}`, id, label: id, kind: "patch", mutates: true, ...over});
const model = (actions: Action[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks: [{t: "actions", k: "0", actions}]});
const text = (el: Element) => el.textContent?.replace(/\s+/g, " ").trim();
const names = () => screen.getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent?.trim());

function host(result: ActionResult = {status: "ok"}): ActionHost & {run: ReturnType<typeof vi.fn>} {
  return {run: vi.fn(async () => result)};
}

beforeEach(() => {
  notificationStore.notifications = [];
});

describe("actions", () => {
  it("draws three buttons, a primary one first, and the rest in a menu", async () => {
    render(Panel, {model: model([action("a"), action("b"), action("c", {intent: "primary"}), action("d"), action("e", {disabled: true, disabledReason: "Not now"})]), actionHost: host()});
    expect(names()).toEqual(["c", "a", "b", "More actions"]);
    await fireEvent.keyDown(screen.getByRole("button", {name: "More actions"}), {key: "Enter"});
    const items = await screen.findAllByRole("menuitem");
    expect(items.map((i) => i.getAttribute("aria-label"))).toEqual(["d", "e"]);
    expect(items[1].getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByRole("menuitem", {description: "Not now"})).toBe(items[1]);
  });

  it("draws nothing that nobody would run", () => {
    render(Panel, {model: model([action("patch"), action("open", {kind: "open"})]), onaction: vi.fn()});
    expect(names()).toEqual(["open"]);
  });

  it("keeps a disabled action reachable, with its reason", async () => {
    const h = host();
    render(Panel, {model: model([action("Renew", {disabled: true, disabledReason: "Read-only mode is on for prod"})]), actionHost: h});
    const button = screen.getByRole("button", {name: "Renew"});
    expect((button as HTMLButtonElement).disabled).toBe(false);
    expect(button.getAttribute("aria-disabled")).toBe("true");
    expect(screen.getByRole("button", {description: "Read-only mode is on for prod"})).toBe(button);
    await fireEvent.click(button);
    expect(h.run).not.toHaveBeenCalled();
  });

  it("is busy while it runs, and a click does nothing", async () => {
    let done: (r: ActionResult) => void = () => undefined;
    const run = vi.fn(() => new Promise<ActionResult>((ok) => (done = ok)));
    render(Panel, {model: model([action("Sync")]), actionHost: {run}});
    const button = screen.getByRole("button", {name: "Sync"});
    await fireEvent.click(button);
    expect(button.getAttribute("aria-busy")).toBe("true");
    await fireEvent.click(button);
    expect(run).toHaveBeenCalledTimes(1);
    done({status: "ok"});
    await waitFor(() => expect(button.hasAttribute("aria-busy")).toBe(false));
  });

  it("asks, with the name to type, and runs only then", async () => {
    const h = host();
    render(Panel, {
      model: model([action("Delete", {kind: "delete", intent: "danger", confirm: {title: "Delete db?", body: "Its data is lost.", typeToConfirm: "db", confirmLabel: "Delete it"}})]),
      actionHost: h,
      plugin: "example",
    });
    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    const dialog = await screen.findByRole("alertdialog", {name: "Delete db?"});
    expect(screen.getByRole("alertdialog", {description: "Its data is lost."})).toBe(dialog);
    expect(text(dialog)).toContain("Plugin example");
    const input = within(dialog).getByRole("textbox", {name: "Type db to confirm"});
    await waitFor(() => expect(document.activeElement).toBe(input));
    const ok = within(dialog).getByRole("button", {name: "Delete it"});
    await fireEvent.click(ok);
    expect(h.run).not.toHaveBeenCalled();
    await fireEvent.input(input, {target: {value: "db"}});
    await fireEvent.keyDown(input, {key: "Enter"});
    await waitFor(() => expect(h.run).toHaveBeenCalledTimes(1));
    expect(h.run.mock.calls[0][0]).toMatchObject({confirmed: true, action: {id: "Delete"}});
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("cannot confirm what an update took away", async () => {
    const h = host();
    const asks = action("Suspend", {confirm: {title: "Suspend?"}});
    const {rerender} = render(Panel, {model: model([asks]), actionHost: h});
    await fireEvent.click(screen.getByRole("button", {name: "Suspend"}));
    const dialog = await screen.findByRole("alertdialog");
    await rerender({model: model([action("Resume")])});
    expect(text(within(dialog).getByRole("status"))).toContain("This action is no longer offered");
    await fireEvent.click(within(dialog).getByRole("button", {name: "Confirm"}));
    expect(h.run).not.toHaveBeenCalled();
    await rerender({model: model([{...asks, disabled: true, disabledReason: "Read-only mode is on for prod"}])});
    expect(text(within(dialog).getByRole("status"))).toContain("Read-only mode is on for prod");
  });

  it("previews the change", async () => {
    const h = {...host(), preview: vi.fn(async () => ({changes: [{path: "spec.suspend", before: "false", after: "true"}]}))};
    render(Panel, {model: model([action("Suspend", {confirm: {title: "Suspend?", preview: true}})]), actionHost: h});
    await fireEvent.click(screen.getByRole("button", {name: "Suspend"}));
    const change = await screen.findByRole("listitem");
    expect(text(change)).toContain("spec.suspend: false → true");
    expect(h.run).not.toHaveBeenCalled();
  });

  it("gives the focus to what comes in the place of a button that went", async () => {
    const {rerender} = render(Panel, {model: model([action("Reconcile"), action("Suspend")]), actionHost: host()});
    screen.getByRole("button", {name: "Suspend"}).focus();
    await rerender({model: model([action("Reconcile"), action("Resume")])});
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", {name: "Resume"})));
  });

  it("draws the actions of a callout", async () => {
    const onaction = vi.fn();
    const go = action("Open", {kind: "navigate"});
    render(Panel, {model: {...model([]), blocks: [{t: "callout", k: "1", title: "Hm", actions: [go]}]}, onaction});
    await fireEvent.click(screen.getByRole("button", {name: "Open"}));
    expect(onaction).toHaveBeenCalledWith(go);
  });
});
