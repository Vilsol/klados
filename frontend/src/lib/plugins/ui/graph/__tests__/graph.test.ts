import {describe, expect, it} from "vitest";
import type {Graph, GraphEdge} from "../../model";
import {curve, head, next, parts, short} from "../graph";

const edge = (from: number, to: number): GraphEdge => ({from, to, path: [0, 0, 1, 0, 1, 1, 2, 1]});
const graph = (layout: Graph["layout"]): Graph => ({
  layout,
  width: 1,
  height: 1,
  boxWidth: 1,
  boxHeight: 1,
  nodes: ["a", "b", "c", "d"].map((k) => ({k, label: k, x: 0, y: 0})),
  edges: [edge(0, 0), edge(0, 2), edge(0, 3), edge(1, 2)],
});

describe("graph", () => {
  it("draws the curves of the model, and an arrow at their end", () => {
    expect(curve([1, 2, 3, 4, 5, 6, 7, 8])).toBe("M1 2C3 4 5 6 7 8");
    expect(head([0, 0, 10, 0, 20, 5, 30, 5])).toBe("30,5 23,1.5 23,8.5");
    expect(head([0, 0, 0, 10, 5, 20, 5, 30])).toBe("5,30 1.5,23 8.5,23");
    expect(head([30, 5, 20, 5, 10, 0, 0, 0])).toBe("0,0 7,3.5 7,-3.5");
  });

  it("follows the lines with the arrows along them, and reads on with the others", () => {
    const go = (g: Graph, from: number, ...keys: string[]) => keys.reduce((at, k) => next(g, at, k) ?? -1, from);
    const lr = graph("layered-lr");
    expect(go(lr, 0, "ArrowRight")).toBe(2);
    expect(go(lr, 0, "ArrowRight", "ArrowRight")).toBe(2);
    expect(go(lr, 2, "ArrowLeft")).toBe(0);
    expect(go(lr, 0, "ArrowDown", "ArrowDown", "ArrowUp")).toBe(1);
    expect(go(lr, 0, "End", "ArrowDown")).toBe(3);
    expect(go(lr, 3, "Home", "ArrowUp")).toBe(0);
    expect(go(graph("layered-tb"), 0, "ArrowDown", "ArrowUp", "ArrowRight")).toBe(1);
    expect(next(lr, 0, "x")).toBeUndefined();
  });

  it("cuts a long name where it says least", () => {
    expect(parts("web")).toEqual(["web", ""]);
    expect(parts("cert-manager-webhook-6f9d8b7c5-x2x4z")).toEqual(["cert-manager-webhook-6f9d8", "b7c5-x2x4z"]);
    expect(short("HTTPRoute/example-of-a-long-one")).toBe("HTTPRoute/example-o…");
  });
});
