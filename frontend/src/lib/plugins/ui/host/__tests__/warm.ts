/** Imports what a host block imports when it needs it: on a busy machine that takes longer than a test waits. */
export async function warm(): Promise<void> {
  await import("$lib/components/panels/LogsPanel.svelte");
  await import("$lib/components/panels/AggregateLogsPanel.svelte");
  await import("$lib/components/panels/TerminalPanel.svelte");
  await import("$lib/realtime/components/detail/LiveYamlEditor.svelte");
  await import("../ObjectText.svelte");
}
