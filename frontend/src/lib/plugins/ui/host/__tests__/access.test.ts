import {describe, expect, it} from "vitest";
import type {PanelPlace} from "../../blocks/context";
import type {Block, Ref} from "../../model";
import {allowed, allowedSelector, editRefused} from "../access";
import {dig} from "../dig";
import {objectText} from "../object-text";

type HostBlock = Parameters<typeof allowed>[2];
const self: Ref = {gvr: "core.v1.pods", namespace: "shop", name: "web-1"};
const other: Ref = {gvr: "core.v1.pods", namespace: "shop", name: "web-2"};
const config: Ref = {gvr: "core.v1.configmaps", namespace: "shop", name: "app"};
const place = (access?: PanelPlace["access"]): PanelPlace => ({context: "k1", object: {gvr: "core.v1.pods", namespace: "shop", name: "web-1"}, access});
const events = {group: "", version: "v1", resource: "events", verbs: ["list", "watch"]};
const maps = {group: "", version: "v1", resource: "configmaps", verbs: ["get"]};
const block = (b: Record<string, unknown>) => ({k: "0", ...b}) as unknown as HostBlock;

describe("what a host block may show", () => {
  const cases: [string, PanelPlace["access"], Partial<Block> & Record<string, unknown>, string | undefined][] = [
    ["events of the panel's object", undefined, {t: "events", for: self}, undefined],
    ["events of another", undefined, {t: "events", for: other}, "is not permitted to list core.v1.events"],
    ["events of another, without watch", {resources: [{...events, verbs: ["list"]}]}, {t: "events", for: other}, "is not permitted to watch core.v1.events"],
    ["events of another, permitted", {resources: [events]}, {t: "events", for: other}, undefined],
    ["yaml of the panel's object", undefined, {t: "yaml", for: self}, undefined],
    ["yaml of another", {resources: [events]}, {t: "yaml", for: config}, "is not permitted to get core.v1.configmaps"],
    ["yaml of another, permitted", {resources: [maps]}, {t: "yaml", for: config}, undefined],
    ["code of another", undefined, {t: "code", source: config}, "is not permitted to get core.v1.configmaps"],
    ["related of another", {resources: [maps]}, {t: "related", for: config}, "shows only the panel's own object"],
    ["metadata of another", {resources: [maps]}, {t: "metadata", for: config}, "shows only the panel's own object"],
    ["logs of the panel's own pod", undefined, {t: "logs", pod: self}, "is not permitted to read logs"],
    ["logs, permitted", {logs: true}, {t: "logs", pod: other}, undefined],
    ["logs of what is no pod", {logs: true}, {t: "logs", pod: config}, "core.v1.configmaps is not a pod"],
    ["a shell with the permission for logs", {logs: true}, {t: "terminal", pod: self}, "is not permitted to open shells"],
    ["a shell, permitted", {exec: true}, {t: "terminal", pod: self}, undefined],
    ["a template of klados", "app", {t: "terminal", pod: other}, undefined],
    ["a kind the cluster lacks", "app", {t: "yaml", for: {...config, served: false}}, "does not serve core.v1.configmaps"],
    ["no object", "app", {t: "yaml"}, "names no object"],
  ];
  for (const [name, access, b, refused] of cases) {
    it(name, () => {
      const got = allowed(place(access), "p", block(b));
      if (refused === undefined) {
        expect(got.refused).toBeUndefined();
      } else {
        expect(got.refused).toContain(refused);
      }
    });
  }

  it("takes the context from the panel, whatever the model says", () => {
    const pod = {...self, context: "k2"} as Ref;
    expect(allowed(place({logs: true}), "p", block({t: "logs", pod, context: "k2"})).target).toEqual({
      context: "k1",
      gvr: "core.v1.pods",
      namespace: "shop",
      name: "web-1",
      self: true,
    });
    expect(allowed(undefined, "p", block({t: "events", for: self})).refused).toBe("this place shows no cluster");
  });

  it("a selector needs the logs permission and a namespace", () => {
    expect(allowedSelector(place(), "p", "shop")).toContain("read logs");
    expect(allowedSelector(place({logs: true}), "p", "")).toBe("it names no namespace");
    expect(allowedSelector(place({logs: true}), "p", "shop")).toBe("");
  });

  it("editing needs update on the kind, also of the panel's own object", () => {
    const target = allowed(place(), "p", block({t: "yaml", for: self})).target;
    expect(target && editRefused(place(), "p", target)).toContain("is not permitted to update core.v1.pods");
    expect(target && editRefused(place("app"), undefined, target)).toBe("");
  });
});

describe("the text of an object", () => {
  const map = {kind: "ConfigMap", apiVersion: "v1", metadata: {name: "app", managedFields: [{}]}, data: {"app.yaml": "a: 1\n", n: "2"}, list: [{image: "x"}]};
  it("reads a path as dig does", () => {
    expect(dig(map, ".data['app.yaml']")).toBe("a: 1\n");
    expect(dig(map, 'list[0].image')).toBe("x");
    expect(dig(map, "list[1].image")).toBeUndefined();
    expect(dig(map, "data.toString")).toBeUndefined();
    expect(() => dig(map, "data..n")).toThrow("malformed at 4");
  });
  it("is YAML in a stable order, without managedFields; a string stays as it is", () => {
    expect(objectText(map, "core.v1.configmaps").text).toBe('apiVersion: v1\ndata:\n  app.yaml: |\n    a: 1\n  n: "2"\nkind: ConfigMap\nlist:\n  - image: x\nmetadata:\n  name: app\n');
    expect(objectText(map, "core.v1.configmaps", "data['app.yaml']")).toMatchObject({text: "a: 1\n", language: "text"});
    expect(objectText({binaryData: {"a.png": "AAAA"}}, "core.v1.configmaps", "binaryData['a.png']")).toMatchObject({text: "AAAA", language: "base64"});
    expect(objectText(map, "core.v1.configmaps", "spec").text).toBeUndefined();
  });
  it("never has a Secret's values", () => {
    const secret = {
      metadata: {name: "db", annotations: {"kubectl.kubernetes.io/last-applied-configuration": "c2VjcmV0"}},
      data: {password: "c2VjcmV0"},
      stringData: {token: "c2VjcmV0"},
    };
    const all = objectText(secret, "core.v1.secrets");
    expect(all).toMatchObject({hidden: true});
    expect(all.text).toContain("password: (hidden)");
    expect(all.text).not.toContain("c2VjcmV0");
    expect(objectText(secret, "core.v1.secrets", "data.password").text).toBe("(hidden)");
  });
  it("is cut at 1 MiB", () => {
    const big = objectText({data: {x: "y".repeat(2 << 20)}}, "core.v1.configmaps", "data.x");
    expect(big.truncated).toBe(true);
    expect(big.text?.length).toBe(1 << 20);
  });
});
