import type {Graph, GraphEdge} from "../model";

// What the web and the native client do alike with a graph that klados laid out
// (PLUGIN_UI.md 4.7.5; internal/native/widgets/graph).

/** The line of an edge as an SVG path: its Bézier curves. */
export function curve([x, y, ...rest]: number[]): string {
  return `M${x} ${y}C${rest.join(" ")}`;
}

const HEAD = 7;

/** The arrow at the end of an edge, as the points of a triangle. */
export function head(path: number[]): string {
  const [cx, cy, x, y] = path.slice(-4);
  const [dx, dy] = Math.abs(x - cx) >= Math.abs(y - cy) ? [Math.sign(x - cx), 0] : [0, Math.sign(y - cy)];
  const [bx, by] = [x - dx * HEAD, y - dy * HEAD];
  const half = HEAD / 2;
  return `${x},${y} ${bx - dy * half},${by - dx * half} ${bx + dy * half},${by + dx * half}`;
}

/** A name in two parts, of which the first may be cut: the end tells the objects of one owner apart. */
export function parts(label: string): [string, string] {
  return label.length > 24 ? [label.slice(0, -10), label.slice(-10)] : [label, ""];
}

/** A label of an edge has room for so much. */
export function short(label: string): string {
  return label.length > 20 ? `${label.slice(0, 19)}…` : label;
}

/** The node that a key leads to from the one at a place, or the same. Along the lines the arrows follow them, across they read on. */
export function next(graph: Graph, at: number, key: string): number | undefined {
  const [onward, back, down, up] = graph.layout === "layered-tb" ? ["ArrowDown", "ArrowUp", "ArrowRight", "ArrowLeft"] : ["ArrowRight", "ArrowLeft", "ArrowDown", "ArrowUp"];
  switch (key) {
    case onward:
      return graph.edges.find((e) => e.from === at && e.to !== at)?.to ?? at;
    case back:
      return graph.edges.find((e) => e.to === at && e.from !== at)?.from ?? at;
    case down:
      return Math.min(at + 1, graph.nodes.length - 1);
    case up:
      return Math.max(at - 1, 0);
    case "Home":
      return 0;
    case "End":
      return graph.nodes.length - 1;
  }
}

/** The lines that leave each node. */
export function leaving(graph: Graph): GraphEdge[][] {
  const out: GraphEdge[][] = graph.nodes.map(() => []);
  for (const e of graph.edges) {
    out[e.from].push(e);
  }
  return out;
}
