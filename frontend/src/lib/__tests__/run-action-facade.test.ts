import {beforeEach, describe, expect, it, vi} from "vitest";

const {runAction, previewAction, listRecentActions} = vi.hoisted(() => ({runAction: vi.fn(), previewAction: vi.fn(), listRecentActions: vi.fn()}));
vi.mock("$lib/transport/clients", async (original) => ({
  ...(await original<typeof import("$lib/transport/clients")>()),
  plugin: {runAction, previewAction, listRecentActions},
}));

import {PluginRunActionResponse_Refusal, PluginRunActionResponse_Status} from "../../gen/klados/v1/plugin_pb";
import {ListRecentActions, PreviewAction, RunAction, UndoAction, newInvocation} from "$api/github.com/Vilsol/klados/internal/services/pluginservice.js";
import {toJsonBytes} from "$lib/transport/clients";

const none = new Uint8Array();
const panel = {pluginName: "p", slot: "detailTab", templateId: "t", context: "k1", revision: 7n, targetUid: "u1"};
const answer = (over: object) => ({status: 1, refusal: 0, message: "", confirmationJson: none, performJson: none, successJson: none, undoSeconds: 0, previewJson: none, fieldErrors: {}, operationId: "", ...over});

describe("RunAction", () => {
  beforeEach(() => runAction.mockReset());

  it("sends the click and reads the answer", async () => {
    runAction.mockResolvedValue(answer({performJson: toJsonBytes({kind: "copy", text: "web"}), successJson: toJsonBytes({toast: "Copied"})}));
    const res = await RunAction({invocation: "i", panel, action: "0:name", input: {n: 1}});
    expect(res).toEqual({status: "ok", refusal: "", message: "", confirmation: null, perform: {kind: "copy", text: "web"}, success: {toast: "Copied"}, undoSeconds: 0, fieldErrors: {}, operation: ""});
    expect(runAction).toHaveBeenCalledWith({invocationId: "i", panel, action: "0:name", row: undefined, inputJson: toJsonBytes({n: 1}), confirms: "", typed: ""});
  });

  it("says what is wrong with a form, field by field", async () => {
    runAction.mockResolvedValue(answer({status: 4, refusal: PluginRunActionResponse_Refusal.INPUT, message: "No.", fieldErrors: {n: "Too many."}}));
    expect(await RunAction({invocation: "i", panel, action: "a"})).toMatchObject({status: "refused", refusal: "input", message: "No.", fieldErrors: {n: "Too many."}});
  });

  it("answers the question it was asked, by its id", async () => {
    runAction.mockResolvedValue(answer({status: 3, confirmationJson: toJsonBytes({id: "q1", pluginTexts: {typeToConfirm: "web"}})}));
    const row = {namespace: "default", name: "web", uid: "u1", version: 9n};
    const {confirmation} = await RunAction({invocation: "i", panel, action: "a", row});
    await RunAction({invocation: "i", panel, action: "a", row, confirms: confirmation!.id, typed: "web"});
    expect(runAction).toHaveBeenLastCalledWith(expect.objectContaining({invocationId: "i", row, confirms: "q1", typed: "web"}));
  });

  // The words are the service's (internal/services/pluginaction.go), by the
  // names of the wire's values.
  it("names every status and refusal", async () => {
    const words = async (kind: "status" | "refusal", values: object) => {
      const out: Record<string, string> = {};
      for (const [name, value] of Object.entries(values)) {
        if (typeof value !== "number" || value === 0) continue;
        runAction.mockResolvedValue(answer({[kind]: value}));
        out[name] = (await RunAction({invocation: "i", panel, action: "a"}))[kind];
      }
      return out;
    };
    expect(await words("status", PluginRunActionResponse_Status)).toEqual({
      OK: "ok", SENT: "sent", CONFIRM: "confirm", REFUSED: "refused", ERROR: "error", UNCERTAIN: "uncertain", RUNNING: "running",
    });
    const refusals = await words("refusal", PluginRunActionResponse_Refusal);
    for (const [name, word] of Object.entries(refusals)) {
      expect(word).toBe(name.toLowerCase().replace(/_(.)/g, (_, c: string) => c.toUpperCase()));
    }
    expect(Object.keys(refusals)).toHaveLength(19);
  });

  it("does not take an answer it does not know for a success", async () => {
    runAction.mockResolvedValue(answer({status: 99}));
    expect((await RunAction({invocation: "i", panel, action: "a"})).status).toBe("uncertain");
  });

  it("undoes by naming what was done, and nothing else", async () => {
    runAction.mockResolvedValue(answer({undoSeconds: 10}));
    expect((await RunAction({invocation: "i", panel, action: "a"})).undoSeconds).toBe(10);
    await UndoAction({invocation: "j", undoes: "i"});
    expect(runAction).toHaveBeenLastCalledWith({invocationId: "j", undoes: "i", confirms: ""});
  });

  it("previews the question it would confirm, and never runs it", async () => {
    const preview = {outcome: "checked", changes: [{path: "spec.suspend", op: "change", before: "false", after: "true"}]};
    previewAction.mockResolvedValue(answer({previewJson: toJsonBytes(preview)}));
    const request = {invocation: "i", panel, action: "a", confirms: "q1"};
    expect(await PreviewAction(request)).toMatchObject({status: "ok", preview});
    expect(previewAction).toHaveBeenLastCalledWith(expect.objectContaining({invocationId: "i", panel, action: "a", confirms: "q1"}));
    await PreviewAction({invocation: "j", undoes: "i", confirms: "q2"});
    expect(previewAction).toHaveBeenLastCalledWith({invocationId: "j", undoes: "i", confirms: "q2"});
    previewAction.mockResolvedValue(answer({status: 4, refusal: 14, message: "changed"}));
    expect(await PreviewAction(request)).toMatchObject({status: "refused", refusal: "changed", preview: null});
    expect(runAction).not.toHaveBeenCalled();
  });

  it("lists the recent actions of a plugin", async () => {
    listRecentActions.mockResolvedValue({resultJson: toJsonBytes([{action: "suspend", status: "ok"}])});
    expect(await ListRecentActions("p")).toEqual([{action: "suspend", status: "ok"}]);
    listRecentActions.mockResolvedValue({resultJson: toJsonBytes(null)});
    expect(await ListRecentActions("p")).toEqual([]);
  });

  it("makes an id for every click", () => {
    expect(newInvocation()).toMatch(/^[0-9a-f]{32}$/);
    expect(newInvocation()).not.toBe(newInvocation());
  });
});
