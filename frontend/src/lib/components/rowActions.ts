// Row action buttons are p-1 around a 13px icon, gap-1 apart. Header and rows
// are separate grids, so the actions track needs a fixed width both agree on;
// it is sized for the most buttons any row shows, with 4px of air either side.
const BUTTON_PX = 13 + 2 * 4;
const GAP_PX = 4;
const MIN_PX = 36;

export function rowActionsTrack(count: number): string {
  const buttons = count * BUTTON_PX + Math.max(0, count - 1) * GAP_PX;
  return `${Math.max(MIN_PX, buttons + 2 * 4)}px`;
}
