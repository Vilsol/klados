import {describe, expect, it} from "vitest";
import {outage} from "../connection";

describe("outage", () => {
  it("has the word of the connection, whatever the watch says", () => {
    for (const phase of ["live", "error", "disconnected"]) {
      expect(outage("error", phase, "state")?.message).toBe("The cluster is unreachable; showing the last known state");
    }
  });

  it("leaves everything else to the watch", () => {
    expect(outage("connected", "error", "state")).toBeUndefined();
    expect(outage("disconnected", "disconnected", "state")).toBeUndefined();
    expect(outage(undefined, "disconnected", "state")).toBeUndefined();
    expect(outage("error", "forbidden", "state")).toBeUndefined();
  });
});
