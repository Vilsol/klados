import {Chunk} from "@codemirror/merge";
import {Text} from "@codemirror/state";
import type {Line} from "./highlight";

/** One row of a side-by-side diff; a unified one draws the left of a run of changes, then its right. */
export type DiffRow =
  | {kind: "same"; left: Line; right: Line}
  | {kind: "change"; left?: Line; right?: Line}
  /** Unchanged lines left out. */
  | {kind: "gap"; count: number};

const CONTEXT = 3;

/** The rows of a diff, unchanged lines far from a change left out unless all. */
export function diffRows(left: Line[], right: Line[], leftText: string, rightText: string, all: boolean): DiffRow[] {
  // With a break after every line, or adding a line would change the one before.
  const a = Text.of([...leftText.split("\n"), ""]);
  const b = Text.of([...rightText.split("\n"), ""]);
  const rows: DiffRow[] = [];
  let atA = 0;
  let atB = 0;

  const same = (count: number, first: boolean, last: boolean) => {
    const head = first ? 0 : CONTEXT;
    const tail = last ? 0 : CONTEXT;
    const hide = !all && count > head + tail + 1 ? count - head - tail : 0;
    for (let i = 0; i < count; i++) {
      if (hide && i === head) {
        rows.push({kind: "gap", count: hide});
        i += hide;
        if (i >= count) {
          break;
        }
      }
      rows.push({kind: "same", left: left[atA + i] ?? [], right: right[atB + i] ?? []});
    }
    atA += count;
    atB += count;
  };

  // A chunk covers whole lines: from the start of its first to past the end
  // of its last; an empty side has from equal to to.
  const range = (doc: Text, from: number, to: number): [number, number] => {
    const start = from > doc.length ? doc.lines : doc.lineAt(from).number - 1;
    return [start, from === to ? start : doc.lineAt(Math.min(doc.length, to - 1)).number];
  };

  for (const chunk of Chunk.build(a, b)) {
    const [fromA, toA] = range(a, chunk.fromA, chunk.toA);
    const [fromB, toB] = range(b, chunk.fromB, chunk.toB);
    same(fromA - atA, atA === 0, false);
    for (let i = 0; i < Math.max(toA - fromA, toB - fromB); i++) {
      rows.push({kind: "change", left: fromA + i < toA ? left[fromA + i] : undefined, right: fromB + i < toB ? right[fromB + i] : undefined});
    }
    atA = toA;
    atB = toB;
  }
  same(left.length - atA, atA === 0, true);
  return rows;
}
