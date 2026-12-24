// Writes the version of a release into the files that packages take it from,
// which have 0.0.1, and into the program: node build/stamp-version.mjs 1.2.3
// (docs/RELEASING.md).
import {readFileSync, writeFileSync} from "node:fs";

const version = process.argv[2] ?? "";
const [, numbers] = /^(\d+\.\d+\.\d+)(-[0-9A-Za-z.-]+)?$/.exec(version) ?? [];
if (!numbers) {
  throw new Error(`${version || "(nothing)"} is no version like 1.2.3 or 1.2.3-rc.1`);
}
const stamp = (file, count, to, from = "0.0.1") => {
  const url = new URL(file, import.meta.url);
  const parts = readFileSync(url, "utf8").split(from);
  if (parts.length !== count + 1) {
    throw new Error(`${file} has ${from} in ${parts.length - 1} places, not in ${count}`);
  }
  writeFileSync(url, parts.join(to));
};
stamp("linux/nfpm/nfpm.yaml", 1, version);
stamp("../internal/logging/version.go", 1, `release = "${version}"`, 'release = ""');
// Windows and macOS take numbers only.
stamp("darwin/Info.plist", 2, numbers);
stamp("windows/info.json", 2, numbers);
stamp("windows/wails.exe.manifest", 1, numbers);
stamp("windows/nsis/wails_tools.nsh", 1, numbers);
