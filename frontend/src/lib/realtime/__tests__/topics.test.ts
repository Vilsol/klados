import {afterEach, describe, expect, it, vi} from "vitest";
import {ErrorCode, SubKind} from "../../../gen/klados/v1/realtime_pb";
import {RealtimeClient} from "../client";
import {subscribeTopic} from "../topics";
import {FakeScheduler, FakeServer, tick} from "./fake";
import {bytes} from "./scripted-objects";

const clients: RealtimeClient[] = [];
afterEach(() => {
  for (const c of clients.splice(0)) {
    c.close();
  }
});

describe("subscribeTopic", () => {
  it("refetches once subscribed and after an overflow, delivers payloads and refetches when refused", async () => {
    const server = new FakeServer();
    const scheduler = new FakeScheduler();
    const client = new RealtimeClient({transport: server.transport, scheduler, random: () => 0.5});
    clients.push(client);
    client.start();
    const session = await server.session(0);
    session.welcome();
    await tick();
    const payload = vi.fn();
    const resync = vi.fn();
    const close = subscribeTopic(client, "cluster:kind:health", {payload, resync});
    await session.waitFor("subscribeTopics");
    const sub = session.of("subscribeTopics")[0];
    expect(sub?.topics).toEqual(["cluster:kind:health"]);
    const subId = sub?.subId ?? 0;

    session.send({case: "topicsSubscribed", value: {subId}});
    await tick();
    expect(resync).toHaveBeenCalledTimes(1);

    session.send({case: "topicEvents", value: {subId, events: [{name: "cluster:kind:health", payloadJson: bytes({status: "ok"})}]}});
    await tick();
    expect(payload).toHaveBeenCalledWith({status: "ok"});

    session.send({case: "topicOverflow", value: {subId}});
    await tick();
    scheduler.runFrames();
    await session.waitFor("subscribeTopics", 2);
    session.send({case: "topicsSubscribed", value: {subId}});
    await tick();
    expect(resync).toHaveBeenCalledTimes(2);

    session.send({case: "subError", value: {kind: SubKind.TOPICS, id: subId, code: ErrorCode.UNIMPLEMENTED, message: ""}});
    await tick();
    expect(resync).toHaveBeenCalledTimes(3);
    close();
  });
});
