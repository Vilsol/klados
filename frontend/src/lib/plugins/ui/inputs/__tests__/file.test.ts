import {describe, expect, it} from "vitest";
import {readFile} from "../file";

const file = (name: string, ...bytes: (string | Uint8Array<ArrayBuffer>)[]) => new File(bytes, name);

describe("readFile", () => {
  it("reads text as it is, a byte order mark included", async () => {
    expect(await readFile(file("a.pem", "\uFEFFé\r\n"), {accept: [".PEM"]})).toEqual({name: "a.pem", size: 7, content: "\uFEFFé\r\n"});
  });
  it("reads any bytes as base64, also large ones", async () => {
    expect(await readFile(file("a", new Uint8Array([0, 255])), {as: "base64"})).toMatchObject({content: "AP8="});
    const big = await readFile(file("b", new Uint8Array(1 << 20)), {as: "base64"});
    expect("content" in big && atob(big.content).length).toBe(1 << 20);
  });
  it("refuses what is too large, not text, or of another kind", async () => {
    expect(await readFile(file("a", "12345"), {maxSize: 4})).toEqual({problem: "a is too large: 5 bytes, and at most 4 are allowed."});
    expect(await readFile(file("a", new Uint8Array([0xff, 0xfe])), {})).toEqual({problem: "a is not a text file."});
    expect(await readFile(file("a.zip", "x"), {accept: [".pem", ".crt"]})).toEqual({problem: "a.zip is not a .pem or .crt file."});
  });
});
