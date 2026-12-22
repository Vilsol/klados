import {RealtimeClient} from "$lib/realtime/client";
import {FakeServer} from "$lib/realtime/__tests__/fake";
import {ScriptedView, type ScriptRow} from "$lib/realtime/__tests__/scripted-view";

// A session in the page that answers every view with the same few nodes.

const text = (value: string) => ({v: {case: "s" as const, value}});
const int = (value: number) => ({v: {case: "i" as const, value: BigInt(value)}});

const nodes: ScriptRow[] = Array.from({length: 40}, (_, i) => {
  const name = i === 1 ? "ip-10-0-113-27.eu-central-1.compute.internal-with-a-long-name" : `worker-${i + 1}`;
  return {
    uid: `u${i}`,
    name,
    namespace: "",
    cells: {
      "cel:name": text(name),
      "cel:metadata.name": text(name),
      "cel:ready": i === 3 ? {v: {case: "state" as const, value: 3}} : text(i === 2 ? "NotReady" : "Ready"),
      "cel:tone": text(i === 2 ? "error" : "ok"),
      "cel:taints": int(i % 3),
      "cel:memory": text(`${16 * (i + 1)}Gi`),
      "cel:age": text(new Date(Date.parse("2026-12-20T12:00:00Z") - i * 7_200_000).toISOString()),
    },
  };
});

export function viewClient(): RealtimeClient {
  const server = new FakeServer();
  const client = new RealtimeClient({transport: server.transport});
  client.start();
  answer(server);
  return client;
}

async function answer(server: FakeServer) {
  const session = await server.session(0);
  session.welcome(45);
  const views = new Map<number, ScriptedView>();
  setInterval(() => {
    for (const {viewId} of session.of("openView")) {
      const view = views.get(viewId) ?? new ScriptedView(session, viewId, nodes);
      views.set(viewId, view);
      view.push();
    }
  }, 50);
}
