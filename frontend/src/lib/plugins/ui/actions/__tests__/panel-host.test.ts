import {Code, ConnectError} from "@connectrpc/connect";
import {beforeEach, describe, expect, it, vi} from "vitest";

const {RunAction, UndoAction, PreviewAction, RevealSecret} = vi.hoisted(() => ({RunAction: vi.fn(), UndoAction: vi.fn(), PreviewAction: vi.fn(), RevealSecret: vi.fn()}));
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({RunAction, UndoAction, PreviewAction, RevealSecret}));

import type {PanelState} from "../../../../../gen/klados/v1/realtime_pb";
import {panelActions} from "../panel-host";

const target = {plugin: "flux-ui", slot: "detailTab", templateId: "t", context: "k1"};
const panel = {pluginName: "flux-ui", slot: "detailTab", templateId: "t", context: "k1", revision: 7n, targetUid: "u1"};

describe("panelActions", () => {
  beforeEach(() => RunAction.mockReset());

  it("names the state on screen, and none before there is one", () => {
    const store: {state: PanelState | undefined} = {state: undefined};
    const host = panelActions(store, target);
    expect(host.shown()).toBeUndefined();
    store.state = {revision: 7n, targetUid: "u1"} as PanelState;
    expect(host.shown()).toEqual(panel);
  });

  it("parts the host's facts from the template's words, and carries the yes", async () => {
    const host = panelActions({state: undefined}, target);
    const request = {invocation: "i", panel, action: "0:delete"};
    RunAction.mockResolvedValue({status: "confirm", refusal: "", message: "", perform: null, success: null, confirmation: {id: "q1", plugin: "flux-ui", cluster: "prod", target: {name: "apps"}, targetUid: "u1", danger: true, effect: {kind: "delete", text: "Deletes the object.", count: 1}, pluginTexts: {label: "Delete", title: "Delete apps?"}}});
    const {status, question} = await host.run(request);
    expect(status).toBe("confirm");
    expect(question).toEqual({id: "q1", facts: {plugin: "flux-ui", cluster: "prod", target: {name: "apps"}, danger: true, kind: "delete", effect: "Deletes the object.", count: 1}, label: "Delete", title: "Delete apps?"});
    expect(RunAction).toHaveBeenLastCalledWith(expect.objectContaining({confirms: undefined}));
    RunAction.mockResolvedValue({status: "ok", refusal: "", message: "", perform: null, success: {toast: "Gone"}, confirmation: null});
    expect(await host.run({...request, agreed: {question: "q1", typed: "apps"}})).toMatchObject({status: "ok", success: {toast: "Gone"}});
    expect(RunAction).toHaveBeenLastCalledWith({...request, row: undefined, rows: undefined, after: undefined, input: undefined, confirms: "q1", typed: "apps"});
  });

  it("holds a dialog to the object it was opened for", () => {
    const store = {state: {revision: 7n, targetUid: "u2"} as PanelState};
    expect(panelActions(store, target, "u1").shown()?.targetUid).toBe("u1");
  });

  it("asks for a value of a Secret of the state on screen, once more when another one came meanwhile", async () => {
    const store = {state: {revision: 7n, targetUid: "u1"} as PanelState};
    const secret = (copy: boolean) => panelActions(store, target).secret?.({t: "secret", key: "password", name: "db", namespace: "shop", rev: "1"}, copy);
    RevealSecret.mockResolvedValueOnce("YQ==");
    expect(await secret(true)).toBe("YQ==");
    expect(RevealSecret).toHaveBeenLastCalledWith(panel, {key: "password", name: "db", namespace: "shop", copy: true});
    RevealSecret.mockImplementationOnce(async () => {
      store.state = {...store.state, revision: 8n};
      throw new ConnectError("what you clicked is out of date", Code.NotFound);
    });
    RevealSecret.mockResolvedValueOnce("Yg==");
    expect(await secret(false)).toBe("Yg==");
    expect(RevealSecret).toHaveBeenLastCalledWith({...panel, revision: 8n}, {key: "password", name: "db", namespace: "shop", copy: false});
    RevealSecret.mockRejectedValue(new ConnectError("the view shows no such value", Code.NotFound));
    await expect(secret(false)).rejects.toThrow("the view shows no such value");
    expect(RevealSecret).toHaveBeenCalledTimes(4);
  });

  it("sends an undo and a preview, and says why there is none", async () => {
    const host = panelActions({state: undefined}, target);
    const request = {invocation: "i2", panel, action: "a", undoes: "i1", agreed: {question: "q1", typed: ""}};
    UndoAction.mockResolvedValue({status: "ok", success: {toast: "Back"}, confirmation: null});
    expect(await host.run(request)).toMatchObject({status: "ok"});
    expect(UndoAction).toHaveBeenCalledWith({invocation: "i2", undoes: "i1", confirms: "q1"});
    PreviewAction.mockResolvedValueOnce({status: "ok", message: "", preview: {outcome: "checked"}});
    expect(await host.preview?.(request)).toEqual({outcome: "checked"});
    expect(PreviewAction).toHaveBeenCalledWith({invocation: "i2", undoes: "i1", confirms: "q1"});
    PreviewAction.mockResolvedValueOnce({status: "refused", message: "other previews are still being made", preview: null});
    await expect(host.preview?.({...request, undoes: undefined})).rejects.toThrow("other previews are still being made");
  });
});
