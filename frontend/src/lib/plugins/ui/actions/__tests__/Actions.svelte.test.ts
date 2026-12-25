import {fireEvent, render, screen, waitFor, within} from "@testing-library/svelte";
import {beforeEach, describe, expect, it, vi} from "vitest";
import {notificationStore} from "$lib/stores/notification.svelte";
import {Panel} from "../../index";
import type {Action, PanelModel} from "../../model";
import type {ActionAnswer, ActionHost, ActionPreview} from "../host";
import {changesAtOnce} from "../state";

const action = (id: string, over: Partial<Action> = {}): Action => ({t: "action", k: `0:${id}`, id, label: id, kind: "patch", mutates: true, ...over});
const model = (actions: Action[]): PanelModel => ({model: "model/1.0", slot: "detailTab", template: "t", blocks: [{t: "actions", k: "0", actions}]});
const text = (el: Element) => el.textContent?.replace(/\s+/g, " ").trim();
const names = () => screen.getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent?.trim());

const shown = () => ({pluginName: "example", slot: "detailTab", templateId: "t", context: "k1", revision: 1n});
function host(result: ActionAnswer = {status: "ok"}): ActionHost & {run: ReturnType<typeof vi.fn>} {
  return {shown, run: vi.fn(async () => result)};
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
    render(Panel, {model: model([action("patch"), action("open", {kind: "open", ref: {name: "web"}})]), onaction: vi.fn()});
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
    let done: (r: ActionAnswer) => void = () => undefined;
    const run = vi.fn(() => new Promise<ActionAnswer>((ok) => (done = ok)));
    render(Panel, {model: model([action("Sync")]), actionHost: {shown, run}});
    const button = screen.getByRole("button", {name: "Sync"});
    await fireEvent.click(button);
    expect(button.getAttribute("aria-busy")).toBe("true");
    await fireEvent.click(button);
    expect(run).toHaveBeenCalledTimes(1);
    done({status: "ok"});
    await waitFor(() => expect(button.hasAttribute("aria-busy")).toBe(false));
  });

  it("asks what the server asks, with the name to type, and runs only then", async () => {
    const h = host({status: "ok"});
    h.run.mockResolvedValueOnce({
      status: "confirm",
      question: {
        id: "q1",
        facts: {plugin: "example", cluster: "prod", target: {kind: "Database", namespace: "shop", name: "db"}, kind: "delete", effect: "Deletes the object, and then everything that it owns.", danger: true},
        label: "Delete",
        title: "Delete db?",
        body: "Its data is lost.",
        typeToConfirm: "db",
        confirmLabel: "Delete it",
      },
    });
    render(Panel, {model: model([action("Delete", {kind: "delete", intent: "danger", confirm: {title: "Not this"}})]), actionHost: h});
    await fireEvent.click(screen.getByRole("button", {name: "Delete"}));
    const dialog = await screen.findByRole("alertdialog", {name: "Delete Database shop/db?", description: /Deletes the object, and then/});
    expect(text(within(dialog).getByRole("group", {name: "The plugin says"}))).toBe("The plugin says Delete db? Its data is lost. It calls this “Delete it”.");
    const facts = within(dialog).getByRole("group", {name: "What klados will do"});
    expect([...facts.querySelectorAll("dt")].map((dt) => `${text(dt)}: ${text(dt.nextElementSibling as Element)}`)).toEqual([
      "Change: Deletes the object, and then everything that it owns.",
      "Object: Database shop/db",
      "Cluster: prod",
      "Plugin: example",
    ]);
    const input = within(dialog).getByRole("textbox", {name: "Type db to confirm"});
    await waitFor(() => expect(document.activeElement).toBe(input));
    await fireEvent.click(within(dialog).getByRole("button", {name: "Delete", description: /has to be typed first/}));
    expect(h.run).toHaveBeenCalledTimes(1);
    await fireEvent.input(input, {target: {value: "db"}});
    await waitFor(() => expect(within(dialog).getByRole("button", {name: "Delete"}).getAttribute("aria-disabled")).toBeNull());
    await fireEvent.keyDown(input, {key: "Enter"});
    await waitFor(() => expect(h.run).toHaveBeenCalledTimes(2));
    expect(h.run.mock.calls[1][0]).toEqual({...h.run.mock.calls[0][0], agreed: {question: "q1", typed: "db"}});
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("takes no yes from the click or the key that brought the question up", async () => {
    vi.useFakeTimers();
    try {
      const h = host({status: "confirm", question: {id: "q1", facts: {plugin: "example", cluster: "prod", kind: "command", effect: "Runs the plugin's own code."}, label: "Open", title: "Open?"}});
      render(Panel, {model: model([action("Open")]), actionHost: h});
      await fireEvent.click(screen.getByRole("button", {name: "Open"}));
      await vi.advanceTimersByTimeAsync(300);
      const run = screen.getByRole("button", {name: "Run"});
      await fireEvent.click(run);
      expect(await fireEvent.keyDown(run, {key: "Enter", repeat: true})).toBe(false);
      expect(h.run).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(300);
      await fireEvent.click(run);
      expect(h.run).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows what the cluster says would change, once the question is open, and does not wait for it", async () => {
    const question = {id: "q1", facts: {plugin: "example", cluster: "prod", target: {gvr: "v1.pods", name: "db"}, kind: "patch", effect: "Changes the object."}, label: "Sync", title: "Sync?", preview: "show" as const};
    const h = {...host({status: "confirm", question}), preview: vi.fn()};
    let told: (p: ActionPreview) => void = () => undefined;
    h.preview.mockReturnValueOnce(new Promise((ok) => (told = ok)));
    render(Panel, {model: model([action("Sync")]), actionHost: h});
    await fireEvent.click(screen.getByRole("button", {name: "Sync"}));
    const dialog = await screen.findByRole("alertdialog", {name: "Change v1.pods db?"});
    expect(h.preview).toHaveBeenCalledTimes(1);
    expect(h.preview.mock.calls[0][0]).toEqual({...h.run.mock.calls[0][0], agreed: {question: "q1", typed: ""}});
    within(dialog).getByText("Asking the cluster what would change…");
    await waitFor(() => expect(within(dialog).getByRole("button", {name: "Change"}).getAttribute("aria-disabled")).toBeNull());
    told({
      outcome: "checked",
      changes: [
        {path: "metadata.labels.mark", op: "add", after: '"yes"'},
        {path: "spec.suspend", op: "change", before: "false", after: "true"},
        {path: "data.password", op: "remove", hidden: true},
      ],
      more: 3,
    });
    const changes = await within(dialog).findByRole("group", {name: "Changes"});
    within(dialog).getByText("The cluster checked this. What changes:");
    expect([...changes.querySelectorAll("p")].map((p) => text(p))).toEqual([
      "metadata.labels.mark",
      '+ after: "yes"',
      "spec.suspend",
      "− before: false",
      "+ after: true",
      "data.password",
      "− before: (hidden)",
      "3 more changes",
    ]);
  });

  it.each([
    [{outcome: "checked"}, "The cluster checked this: it changes nothing."],
    [{outcome: "unchecked", why: "no answer in time"}, "The cluster did not check this (no answer in time); klados finds nothing that changes."],
    [{outcome: "unchecked", why: "no answer in time", changes: [{path: "a", op: "remove", before: "1"}]}, "The cluster did not check this (no answer in time). What klados works out that changes:"],
    [{outcome: "refused", why: "a policy does not allow it"}, "The cluster would refuse this: a policy does not allow it"],
    [{outcome: "checked", object: "kind: Pod"}, "The cluster checked this. The new object:"],
  ] as [ActionPreview, string][])("says how much a preview is worth: %j", async (preview, says) => {
    const question = {id: "q1", facts: {plugin: "example", cluster: "prod", effect: "Changes the object."}, label: "Sync", title: "Sync?", preview: "offer" as const};
    const h = {...host({status: "confirm", question}), preview: vi.fn().mockResolvedValue(preview)};
    render(Panel, {model: model([action("Sync")]), actionHost: h});
    await fireEvent.click(screen.getByRole("button", {name: "Sync"}));
    const show = await screen.findByRole("button", {name: "Show what would change"});
    expect(h.preview).not.toHaveBeenCalled();
    await fireEvent.click(show);
    await screen.findByText(says);
  });

  it("puts the focus on Cancel when the answer destroys something, and Escape is a no", async () => {
    const h = host({status: "confirm", question: {id: "q", facts: {plugin: "example", cluster: "prod", effect: "Evicts its pods.", danger: true}, label: "Drain", title: "Drain?"}});
    render(Panel, {model: model([action("Drain")]), actionHost: h});
    await fireEvent.click(screen.getByRole("button", {name: "Drain"}));
    const cancel = await screen.findByRole("button", {name: "Cancel"});
    await waitFor(() => expect(document.activeElement).toBe(cancel));
    await fireEvent.keyDown(cancel, {key: "Escape"});
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(h.run).toHaveBeenCalledTimes(1);
  });

  it("gives the focus to what comes in the place of a button that went", async () => {
    const {rerender} = render(Panel, {model: model([action("Reconcile"), action("Suspend")]), actionHost: host()});
    screen.getByRole("button", {name: "Suspend"}).focus();
    await rerender({model: model([action("Reconcile"), action("Resume")])});
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", {name: "Resume"})));
  });

  it("draws the actions of a callout", async () => {
    const onaction = vi.fn();
    const go = action("Open", {kind: "navigate", navigate: {to: "events"}});
    render(Panel, {model: {...model([]), blocks: [{t: "callout", k: "1", title: "Hm", actions: [go]}]}, onaction});
    await fireEvent.click(screen.getByRole("button", {name: "Open"}));
    expect(onaction).toHaveBeenCalledWith(go);
  });
});

it("says of an action that it changes the cluster at once only if nobody is asked", () => {
  const patch = (over: Partial<Action> = {}) => ({t: "action", k: "a", id: "a", label: "A", kind: "patch", mutates: true, target: {gvr: "apps.v1.deployments", name: "web"}, ...over}) as Action;
  expect(changesAtOnce(patch())).toBe("Changes deployments web at once");
  expect(changesAtOnce(patch({asks: true}))).toBeUndefined();
  expect(changesAtOnce(patch({confirm: {title: "Sure?"}}))).toBeUndefined();
  expect(changesAtOnce(patch({then: patch({target: {gvr: "core.v1.pods", name: "b"}})}))).toBe("Changes deployments web and then pods b at once");
  expect(changesAtOnce(patch({then: patch({asks: true})}))).toBeUndefined();
  expect(changesAtOnce(patch({mutates: false}))).toBeUndefined();
});
