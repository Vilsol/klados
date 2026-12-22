import {describe, it, expect} from "vitest";
import {render, screen} from "@testing-library/svelte";

import TemplateProblems from "../TemplateProblems.svelte";

describe("TemplateProblems", () => {
  it("lists every problem with its place, message and fix, grouped by file", () => {
    render(TemplateProblems, {
      props: {
        ui: {
          vocabulary: "ui/1.0",
          files: [
            {file: "ui/tab.yaml", slot: "detailTab", id: "tab", loaded: false, errors: 2, warnings: 0},
            {file: "ui/col.yaml", slot: "listColumn", id: "col", loaded: true, errors: 0, warnings: 1},
          ],
          problems: [
            {file: "ui/col.yaml", line: 7, column: 11, path: "/value/tone", message: "`warning` is not one of the words tone takes", fix: "did you mean warn?", severity: "warning"},
            {file: "ui/tab.yaml", line: 6, column: 5, path: "/blocks/0/tabel", message: "`tabel` is not a field of a block", fix: "did you mean table?", severity: "error"},
            {file: "ui/tab.yaml", line: 9, column: 34, path: "/blocks/1/text", message: "row is only bound in a table's columns", severity: "error"},
          ],
        },
      },
    });
    expect(screen.getByText(/Loaded with problems: 1 of 2 templates were not loaded/)).toBeTruthy();
    expect(screen.getByText("ui/tab.yaml: 2 problems")).toBeTruthy();
    expect(screen.getByText("ui/col.yaml: 1 problem")).toBeTruthy();
    expect(screen.getByText("6:5")).toBeTruthy();
    expect(screen.getByText("9:34")).toBeTruthy();
    expect(screen.getByText("`tabel` is not a field of a block")).toBeTruthy();
    expect(screen.getByText("did you mean table?")).toBeTruthy();
    expect(screen.getByText("/blocks/0/tabel:")).toBeTruthy();
    expect(screen.getByText("warning:")).toBeTruthy();
  });

  it("says so when every template loaded", () => {
    render(TemplateProblems, {
      props: {ui: {vocabulary: "ui/1.0", files: [{file: "ui/tab.yaml", loaded: true, errors: 0, warnings: 0}], problems: null}},
    });
    expect(screen.getByText("1 template loaded without problems.")).toBeTruthy();
  });

  it("lists what failed while it was shown, with a count", () => {
    render(TemplateProblems, {
      props: {
        ui: {vocabulary: "ui/1.0", files: [{file: "ui/tab.yaml", loaded: true, errors: 0, warnings: 0}], problems: null},
        failures: [
          {file: "ui/tab.yaml", line: 5, column: 20, expr: "int(status.phase)", kind: "error", count: 12},
          {file: "ui/tab.yaml", line: 9, column: 3, expr: "spec.x", kind: "type", count: 1},
        ],
      },
    });
    expect([...screen.getByRole("list", {name: "Failed while shown"}).children].map((li) => li.textContent?.replace(/\s+/g, " ").trim())).toEqual([
      "ui/tab.yaml:5:20 12 times int(status.phase) failed for the object",
      "ui/tab.yaml:9:3 1 time spec.x gave a value of the wrong type",
    ]);
  });
});
