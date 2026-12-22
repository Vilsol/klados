import {GetResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import {serverMessage} from "$lib/utils/errors";
import type {Target} from "./access";

type Obj = Record<string, unknown> & {metadata?: {resourceVersion?: string; managedFields?: unknown}};

/**
 * The object as the cluster has it, read again when a new version is seen:
 * the cache's copy lacks last-applied-configuration and binaryData.
 */
export class RawObject {
  current = $state.raw<Obj | undefined>(undefined);
  failure = $state("");
  #version: string | undefined;
  #seq = 0;

  read(t: Target, version: string): void {
    if (version === this.#version && !this.failure) {
      return;
    }
    this.#version = version;
    const seq = ++this.#seq;
    GetResourceRaw(t.context, t.gvr, t.namespace, t.name).then(
      (obj) => {
        if (seq === this.#seq && obj) {
          this.current = obj as Obj;
          this.failure = "";
        }
      },
      (e: unknown) => {
        if (seq === this.#seq) {
          this.failure = serverMessage(e);
        }
      },
    );
  }

  close(): void {
    this.#seq++;
  }
}
