import {afterEach, describe, expect, it, vi} from "vitest";
import {FilterTerm_Field} from "../../../../../gen/klados/v1/realtime_pb";
import {FakeScheduler, FakeServer, tick} from "../../../../realtime/__tests__/fake";
import {ScriptedView, rows} from "../../../../realtime/__tests__/scripted-view";
import {RealtimeClient} from "../../../../realtime/client";
import {ObjectSource} from "../app-sources.svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/schemaservice.js", () => ({GetSchema: vi.fn()}));

let client: RealtimeClient | undefined;
afterEach(() => client?.close());

describe("ObjectSource", () => {
  it("opens the model's view, searches by name on the server, loads the rows on screen and closes", async () => {
    const server = new FakeServer();
    const scheduler = new FakeScheduler();
    client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const source = new ObjectSource(
      client,
      {context: "k1", gvr: "core.v1.pods", namespaces: ["default"], filter: {terms: [{field: "FIELD_LABEL", value: "app=x"}]}},
      scheduler,
    );
    await session.waitFor("openView");
    const opened = session.of("openView")[0];
    expect(opened?.query).toMatchObject({
      context: "k1",
      gvr: "core.v1.pods",
      namespaces: ["default"],
      filter: {terms: [{field: FilterTerm_Field.LABEL, value: "app=x"}]},
    });
    const view = new ScriptedView(session, opened?.viewId ?? 0, rows(1000));
    view.push();
    await tick();
    await tick();
    scheduler.runFrames();
    await tick();
    expect(source.total).toBe(1000);
    expect(source.at(0)).toEqual({key: "default/pod-0000000", label: "pod-0000000", description: "default"});

    source.viewport(900, 10);
    scheduler.runFrames();
    await session.waitFor("setWindow");
    view.push();
    await tick();
    await tick();
    scheduler.runFrames();
    await tick();
    expect(source.at(905)?.label).toBe("pod-0000905");

    source.search(" web ");
    await session.waitFor("updateView");
    expect(session.of("updateView")[0]?.query?.filter?.terms.map((t) => [t.field, t.value])).toEqual([
      [FilterTerm_Field.LABEL, "app=x"],
      [FilterTerm_Field.NAME, "web"],
    ]);
    source.close();
    await session.waitFor("closeView");
  });
});
