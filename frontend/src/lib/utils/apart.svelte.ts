/**
 * Makes what may outlive the component that needs it first. A $derived belongs to the component, or the effect, that
 * is at work when it is made: after the end of that svelte does not compute it again, and warns only in the console.
 */
export function apart<T>(make: () => T): T {
  let made: T | undefined;
  $effect.root(() => {
    made = make();
  });
  return made as T;
}
