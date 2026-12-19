import {createSubscriber} from "svelte/reactivity";

// The renderer's clock for relative times, durations and time ranges when the
// parent supplies no `now`. One interval for every reader, started by the first
// and stopped after the last. A second suffices: a relative time changes its
// text every second under a minute and less often after, and Svelte leaves the
// DOM alone when the text is the same.

let current = Date.now();
let live = false;

const subscribe = createSubscriber((update) => {
  live = true;
  current = Date.now();
  const id = setInterval(() => {
    current = Date.now();
    update();
  }, 1000);
  return () => {
    live = false;
    clearInterval(id);
  };
});

export function clockNow(): number {
  subscribe();
  return live ? current : Date.now();
}
