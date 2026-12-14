import { describe, it, expect } from "vitest";
import {
  getConditions,
  findWarnings,
  type Condition,
} from "../conditions";

describe("getConditions", () => {
  it("returns [] when status.conditions missing", () => {
    expect(getConditions({ metadata: {} })).toEqual([]);
    expect(getConditions({ status: {} })).toEqual([]);
  });

  it("returns [] when conditions isn't a valid array of objects", () => {
    expect(getConditions({ status: { conditions: "oops" } })).toEqual([]);
    expect(getConditions({ status: { conditions: [{ notATypeField: true }] } })).toEqual([]);
  });

  it("extracts valid conditions", () => {
    const obj = {
      status: {
        conditions: [
          { type: "Ready", status: "True", reason: "Ok", message: "all good" },
          { type: "Available", status: "False" },
        ],
      },
    };
    const c = getConditions(obj);
    expect(c.length).toBe(2);
    expect(c[0].type).toBe("Ready");
    expect(c[0].status).toBe("True");
  });
});

describe("findWarnings", () => {
  const c = (type: string, status: "True" | "False" | "Unknown", reason = "", message = ""): Condition => ({
    type, status, reason, message, lastTransitionTime: "",
  });

  it("flags Ready=False", () => {
    const w = findWarnings([c("Ready", "False", "NotReady", "pod not ready")]);
    expect(w.length).toBe(1);
    expect(w[0].type).toBe("Ready");
    expect(w[0].message).toBe("pod not ready");
  });

  it("flags Degraded=True", () => {
    expect(findWarnings([c("Degraded", "True", "Issues", "degraded")]).length).toBe(1);
  });

  it("does not flag Ready=True or Degraded=False", () => {
    expect(findWarnings([c("Ready", "True"), c("Degraded", "False")])).toEqual([]);
  });
});
