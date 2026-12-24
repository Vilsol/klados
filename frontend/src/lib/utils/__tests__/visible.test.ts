import {describe, expect, it} from "vitest";
import {visibleName} from "../visible";

describe("visibleName", () => {
  it.each([
    ["prod", "prod"],
    ["web 2", "web 2"],
    ["本番 🚀 š", "本番 🚀 š"],
    ["pro\u200bd", "pro\\u200bd"],
    ["prod\u202egnigats", "prod\\u202egnigats"],
    ["a\nb\tc\x1b[2J", "a\\u000ab\\u0009c\\u001b[2J"],
    ["a\u2028b\u00a0c", "a\\u2028b\\u00a0c"],
    ["\ufeffprod\u00ad", "\\ufeffprod\\u00ad"],
    ["x\u3164\u{e0041}", "x\\u3164\\ue0041"],
  ])("%j", (name, shown) => {
    expect(visibleName(name)).toBe(shown);
  });
});
