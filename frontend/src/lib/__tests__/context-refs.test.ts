import {describe, expect, it} from "vitest";
import {contextLabel, contextOfPath, contextOfStateKey, matchContextRef, migrateContextRef, stateKeyOf, withContext} from "$lib/stores/context-refs";

const prodA = {id: "ka", name: "prod", displayName: "prod · a.yaml", sourcePath: "/kube/a.yaml"};
const prodB = {id: "kb", name: "prod", displayName: "prod · b.yaml", sourcePath: "/kube/b.yaml"};
const dev = {id: "kd", name: "dev", displayName: "dev"};
const listed = [prodA, prodB, dev];

describe("matchContextRef", () => {
  it("takes a listed id as it is", () => {
    expect(matchContextRef(listed, "kb")).toEqual({kind: "id", context: prodB});
  });

  it("finds the one context with a unique name", () => {
    expect(matchContextRef(listed, "dev")).toEqual({kind: "name", context: dev});
  });

  it("does not pick one of several contexts of a name", () => {
    expect(matchContextRef(listed, "prod")).toEqual({kind: "ambiguous", candidates: [prodA, prodB]});
  });

  it("says unknown for a reference nothing has", () => {
    expect(matchContextRef(listed, "kgone")).toEqual({kind: "unknown"});
    expect(matchContextRef([], "dev")).toEqual({kind: "unknown"});
  });

  it("prefers an id over a context whose name looks like it", () => {
    const odd = {id: "kz", name: "ka"};
    expect(matchContextRef([odd, prodA], "ka")).toEqual({kind: "id", context: prodA});
  });
});

describe("state keys of GetConfig and GetSession", () => {
  it("is the id unless the name is held", () => {
    expect(stateKeyOf(listed, [], "ka")).toBe("ka");
    expect(stateKeyOf(listed, ["dev"], "ka")).toBe("ka");
  });

  it("is a held name for the first listed context of the name only", () => {
    expect(stateKeyOf(listed, ["prod"], "ka")).toBe("prod");
    expect(stateKeyOf(listed, ["prod"], "kb")).toBe("kb");
  });

  it("maps a stored key back to its context", () => {
    expect(contextOfStateKey(listed, [], "kb")).toBe(prodB);
    expect(contextOfStateKey(listed, ["prod"], "prod")).toBe(prodA);
    expect(contextOfStateKey(listed, [], "prod")).toBeUndefined();
    expect(contextOfStateKey(listed, [], "kgone")).toBeUndefined();
  });
});

describe("migrateContextRef", () => {
  it("turns a stored name into the id it means", () => {
    expect(migrateContextRef(listed, [], "dev")).toBe("kd");
    expect(migrateContextRef(listed, ["prod"], "prod")).toBe("ka");
  });

  it("keeps ids, ambiguous and unknown references as they are", () => {
    expect(migrateContextRef(listed, [], "kb")).toBe("kb");
    expect(migrateContextRef(listed, [], "prod")).toBe("prod");
    expect(migrateContextRef(listed, [], "gone")).toBe("gone");
  });
});

describe("routes", () => {
  it("finds the context of list, detail and settings routes", () => {
    expect(contextOfPath("/c/ka/core.v1.pods/ns/p")).toEqual({ref: "ka", prefix: "/c/", rest: "/core.v1.pods/ns/p"});
    expect(contextOfPath("/c/team%2Fdev")).toEqual({ref: "team/dev", prefix: "/c/", rest: ""});
    expect(contextOfPath("/settings/clusters/ka")).toEqual({ref: "ka", prefix: "/settings/clusters/", rest: ""});
    expect(contextOfPath("/settings/clusters")).toBeNull();
    expect(contextOfPath("/clusters")).toBeNull();
    expect(contextOfPath("/")).toBeNull();
  });

  it("replaces only the context of a route", () => {
    expect(withContext("/c/prod/core.v1.pods/_/n", "ka")).toBe("/c/ka/core.v1.pods/_/n");
    expect(withContext("/settings/clusters/team%2Fdev", "kd")).toBe("/settings/clusters/kd");
    expect(withContext("/clusters", "ka")).toBe("/clusters");
  });
});

describe("contextLabel", () => {
  it("shows the display name, never an id", () => {
    expect(contextLabel(prodB)).toBe("prod · b.yaml");
    expect(contextLabel({id: "kx", name: "x"})).toBe("x");
    expect(contextLabel(undefined)).toBe("Unlisted cluster");
  });
});
