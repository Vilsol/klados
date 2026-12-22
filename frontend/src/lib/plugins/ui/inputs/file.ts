import type {Input} from "../model";
import type {FileDraft} from "./draft";

const DEFAULT_MAX = 1 << 20;

function base64(bytes: Uint8Array): string {
  let s = "";
  // In pieces: a call takes a limited number of arguments.
  for (let i = 0; i < bytes.length; i += 0x8000) {
    s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(s);
}

/** Reads a chosen file as the input wants it, or says why it cannot be used. */
export async function readFile(file: File, input: Pick<Input, "accept" | "maxSize" | "as">): Promise<FileDraft | {problem: string}> {
  const accept = input.accept ?? [];
  if (accept.length > 0 && !accept.some((ext) => file.name.toLowerCase().endsWith(ext.toLowerCase()))) {
    return {problem: `${file.name} is not a ${accept.join(" or ")} file.`};
  }
  const max = input.maxSize ?? DEFAULT_MAX;
  if (file.size > max) {
    return {
      problem: `${file.name} is too large: ${file.size.toLocaleString("en-US")} bytes, and at most ${max.toLocaleString("en-US")} are allowed.`,
    };
  }
  let bytes: Uint8Array;
  try {
    bytes = new Uint8Array(await file.arrayBuffer());
  } catch {
    return {problem: `${file.name} could not be read.`};
  }
  if (input.as === "base64") {
    return {name: file.name, size: bytes.length, content: base64(bytes)};
  }
  try {
    return {name: file.name, size: bytes.length, content: new TextDecoder("utf-8", {fatal: true, ignoreBOM: true}).decode(bytes)};
  } catch {
    return {problem: `${file.name} is not a text file.`};
  }
}
