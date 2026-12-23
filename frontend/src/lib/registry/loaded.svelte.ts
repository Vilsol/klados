// How often the descriptors were loaded: whoever asks registryLoaded() looks
// again after each time.
let loads = $state(0);

export function registryLoaded() {
  return loads > 0;
}

export function setRegistryLoaded() {
  loads++;
}
