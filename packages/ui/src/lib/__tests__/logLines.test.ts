import {describe, expect, it} from "vitest";
import {type LogLine, parseLogLine, putLines} from "../logLines";

const line = (time: number | "", text: string): LogLine => ({time: time === "" ? "" : `2026-01-01T00:00:${String(time).padStart(2, "0")}Z`, text});
const texts = (lines: LogLine[]) => lines.map((l) => l.text).join(" ");

describe("the lines of a log", () => {
  it("have their time or none", () => {
    expect(parseLogLine("2026-01-01T00:00:00.5Z it is on")).toEqual({time: "2026-01-01T00:00:00.5Z", text: "it is on"});
    expect(parseLogLine("it is on")).toEqual({time: "", text: "it is on"});
  });

  it("go among the others by time, and a note stays with the line before it", () => {
    const all = [line(1, "a1"), line(3, "a3"), line("", "note"), line(5, "a5")];
    const put = (...lines: LogLine[]) => texts(putLines(all, "time", lines, 100).lines);
    expect(put(line(2, "b2"), line(3, "b3"), line(6, "b6"))).toBe("a1 b2 a3 note b3 a5 b6");
    expect(put(line(0, "b0"))).toBe("b0 a1 a3 note a5");
    expect(put(line(9, "b9"))).toBe("a1 a3 note a5 b9");
    expect(put()).toBe("a1 a3 note a5");
    expect(texts(putLines([line("", "note")], "time", [line(1, "a1")], 100).lines)).toBe("note a1");
  });

  it("lose the oldest beyond the limit, and take in none that are older after that", () => {
    const all = Array.from({length: 10}, (_, i) => line(i + 10, `l${i}`));
    const after = putLines(all, "end", [line(20, "new")], 10);
    expect([after.dropped, after.lines.length, texts(after.lines.slice(0, 1))]).toEqual([2, 9, "l2"]);
    expect(texts(putLines(after.lines.slice(0, 1), "time", [line(3, "old"), line(12, "late")], 10, true).lines)).toBe("l2 late");
  });
});
