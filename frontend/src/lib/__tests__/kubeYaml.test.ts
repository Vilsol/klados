import {parseYaml, parseYamlDocument, toYaml} from "@klados/ui/kube-yaml";
import {describe, expect, it} from "vitest";
import {itemToYaml} from "../utils/yamlClipboard";

describe("YAML as kubectl reads it", () => {
  it("takes a leading zero for octal", () => {
    const text = 'a: 0644\nb: 0\nc: "0644"\nd: 0899\ne: -010\nf: 644\ng: 0.5\nh: 0o644\n';
    expect(parseYaml(text)).toEqual({a: 420, b: 0, c: "0644", d: 899, e: -8, f: 644, g: 0.5, h: 420});
  });

  it("leaves the user's number as it was when it changes something else", () => {
    const doc = parseYamlDocument("metadata:\n  resourceVersion: \"1\"\ndefaultMode: 0644 # rw-r--r--\nmode: 420\n");
    doc.setIn(["metadata", "resourceVersion"], "2");
    expect(doc.toString()).toBe('metadata:\n  resourceVersion: "2"\ndefaultMode: 0644 # rw-r--r--\nmode: 420\n');
  });

  it("quotes strings that would be something else there", () => {
    const labels = {a: "yes", b: "on", c: "0644", d: "1_000", e: "12:30:45", f: "plain", g: "true"};
    expect(toYaml(labels)).toBe('a: "yes"\nb: "on"\nc: "0644"\nd: "1_000"\ne: "12:30:45"\nf: plain\ng: "true"\n');
    expect(itemToYaml({metadata: {managedFields: [], labels: {enabled: "on"}}})).toBe('metadata:\n  labels:\n    enabled: "on"\n');
    expect(parseYaml(toYaml(labels))).toEqual(labels);
    expect(toYaml({mode: 420})).toBe("mode: 420\n");
  });
});
