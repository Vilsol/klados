import {execFileSync, spawn} from "node:child_process";
import {existsSync, mkdtempSync, rmSync} from "node:fs";
import {tmpdir} from "node:os";
import path from "node:path";
import process from "node:process";
import {createInterface} from "node:readline";
import type {TestProject} from "vitest/node";

// Builds and starts internal/realtime/transport/contractserver with the Go
// toolchain on PATH, and hands its URLs to the contract tests.
function repoRoot(): string {
  for (let dir = process.cwd(); dir !== path.dirname(dir); dir = path.dirname(dir)) {
    if (existsSync(path.join(dir, "go.mod"))) {
      return dir;
    }
  }
  throw new Error("no go.mod above the working directory");
}

export default async function setup(project: TestProject): Promise<() => void> {
  const dir = mkdtempSync(path.join(tmpdir(), "klados-contract-"));
  const bin = path.join(dir, "contractserver");
  execFileSync("go", ["build", "-o", bin, "./internal/realtime/transport/contractserver"], {
    cwd: repoRoot(),
    stdio: "inherit",
  });
  const child = spawn(bin, ["-heartbeat-interval=100ms", "-heartbeat-timeout=500ms"], {
    stdio: ["pipe", "pipe", "inherit"],
  });
  const line = await new Promise<string>((resolve, reject) => {
    createInterface({input: child.stdout}).once("line", resolve);
    child.once("exit", (code) => reject(new Error(`contract server exited with ${code}`)));
  });
  const urls = JSON.parse(line) as {url: string; control: string};
  project.provide("realtimeUrl", urls.url);
  project.provide("realtimeControl", urls.control);
  return () => {
    child.stdin.end();
    child.kill();
    rmSync(dir, {recursive: true, force: true});
  };
}

declare module "vitest" {
  export interface ProvidedContext {
    realtimeUrl: string;
    realtimeControl: string;
  }
}
