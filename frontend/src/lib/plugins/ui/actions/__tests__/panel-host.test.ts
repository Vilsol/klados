import {beforeEach, describe, expect, it, vi} from "vitest";

const RunAction = vi.hoisted(() => vi.fn());
vi.mock("$api/github.com/Vilsol/klados/internal/services/pluginservice.js", () => ({RunAction}));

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
    RunAction.mockResolvedValue({status: "confirm", refusal: "", message: "", perform: null, success: null, confirmation: {plugin: "flux-ui", cluster: "prod", target: {name: "apps"}, danger: true, label: "Delete", title: "Delete apps?"}});
    const {status, question} = await host.run(request);
    expect(status).toBe("confirm");
    expect(question).toEqual({id: "i", facts: {plugin: "flux-ui", cluster: "prod", target: {name: "apps"}, danger: true}, label: "Delete", title: "Delete apps?"});
    expect(RunAction).toHaveBeenLastCalledWith(expect.objectContaining({confirmed: false}));
    RunAction.mockResolvedValue({status: "ok", refusal: "", message: "", perform: null, success: {toast: "Gone"}, confirmation: null});
    expect(await host.run({...request, agreed: {question: "i", typed: "apps"}})).toMatchObject({status: "ok", success: {toast: "Gone"}});
    expect(RunAction).toHaveBeenLastCalledWith({...request, row: undefined, input: undefined, confirmed: true, typed: "apps"});
  });
});
