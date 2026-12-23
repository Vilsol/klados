import {mount, unmount} from "svelte";
import type {ActionPerform} from "./host";

/** Opens klados' own port-forward dialog for a target: the user chooses the local port there, or not to. */
export async function openPortForward(context: string, {target, port}: Pick<ActionPerform, "target" | "port">): Promise<void> {
  const {default: PortForwardDialog} = await import("$lib/components/PortForwardDialog.svelte");
  const pod = target?.gvr === "core.v1.pods";
  const dialog = mount(PortForwardDialog, {
    target: document.body,
    props: {
      prefillContext: context,
      prefillNamespace: target?.namespace ?? "",
      prefillTargetKind: pod ? "pod" : "selector",
      prefillTarget: target?.name ?? "",
      prefillGVR: pod ? "" : (target?.gvr ?? ""),
      prefillRemotePort: port ?? 0,
      onclose: () => void unmount(dialog),
    },
  });
}
