// One topic on the Session (section 9): payloads are hints, so consumers
// refetch on resync, which runs once the subscription is active (also after
// every reconnect and overflow) and when the server refuses it.

import type {RealtimeClient} from "./client";

const decoder = new TextDecoder();

export interface TopicCallbacks {
  payload?(data: unknown): void;
  resync?(): void;
}

export function subscribeTopic(client: RealtimeClient, topic: string, cb: TopicCallbacks): () => void {
  const sub = client.subscribeTopics([topic], {
    subscribed: () => cb.resync?.(),
    events: (batch) => {
      for (const e of batch.events) {
        if (e.name !== topic) {
          continue;
        }
        let data: unknown = null;
        if (e.payloadJson.length > 0) {
          try {
            data = JSON.parse(decoder.decode(e.payloadJson));
          } catch {
            continue;
          }
        }
        cb.payload?.(data);
      }
    },
    error: () => cb.resync?.(),
  });
  return () => sub.close();
}
