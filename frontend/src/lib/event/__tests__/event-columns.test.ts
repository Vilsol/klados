import {describe, expect, it} from "vitest";
import {classifySeverity, eventCount, eventFirstTimestamp, eventTimestamp} from "../event-columns";

describe("event-columns", () => {
  it("classifies Warning vs Normal", () => {
    expect(classifySeverity({type: "Warning"})).toBe("Warning");
    expect(classifySeverity({type: "Normal"})).toBe("Normal");
    expect(classifySeverity({})).toBe("Normal");
  });

  // The cases of TestEventEnricher (internal/resource/enrichers).
  const metadata = {creationTimestamp: "2026-11-01T10:00:00Z"};
  it.each([
    [{metadata, firstTimestamp: "2026-11-01T10:00:00Z", lastTimestamp: "2026-11-01T10:05:00Z", count: 7}, "10:00:00Z", "10:05:00Z", 7],
    [{metadata, eventTime: "2026-11-01T10:01:02Z"}, "10:01:02Z", "10:01:02Z", 1],
    [{metadata, eventTime: "2026-11-01T10:01:02Z", series: {count: 4, lastObservedTime: "2026-11-01T10:09:00Z"}}, "10:01:02Z", "10:09:00Z", 4],
    [{metadata, count: 0}, "10:00:00Z", "10:00:00Z", 1],
  ])("reads when and how often: %o", (event, first, last, count) => {
    expect(eventFirstTimestamp(event)).toContain(first);
    expect(eventTimestamp(event)).toContain(last);
    expect(eventCount(event)).toBe(count);
  });
});
