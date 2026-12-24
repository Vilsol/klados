// Writes the version of a release into the files that packages take it from,
// which have 0.0.1: node build/stamp-version.mjs 1.2.3 (docs/RELEASING.md).
import {readFileSync, writeFileSync} from "node:fs";

const version = process.argv[2] ?? "";
const [, numbers] = /^(\d+\.\d+\.\d+)(-[0-9A-Za-z.-]+)?$/.exec(version) ?? [];
if (!numbers) {
  throw new Error(`${version || "(nothing)"} is no version like 1.2.3 or 1.2.3-rc.1`);
}
const stamp = (file, count, to) => {
  const url = new URL(file, import.meta.url);
  const parts = readFileSync(url, "utf8").split("0.0.1");
  if (parts.length !== count + 1) {
    throw new Error(`${file} has 0.0.1 in ${parts.length - 1} places, not in ${count}`);
  }
  writeFileSync(url, parts.join(to));
};
stamp("linux/nfpm/nfpm.yaml", 1, version);
// Windows and macOS take numbers only.
stamp("darwin/Info.plist", 2, numbers);
stamp("windows/info.json", 2, numbers);
stamp("windows/wails.exe.manifest", 1, numbers);
stamp("windows/nsis/wails_tools.nsh", 1, numbers);
