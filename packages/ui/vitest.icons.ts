import { readFileSync } from 'node:fs'
import type { Plugin } from 'vitest/config'

// The entry of lucide-svelte loads each of its 1,700 icons, for every test file
// anew. A module under test gets the ones that it names instead.
export const onlyNamedIcons = (): Plugin => {
  const dist = new URL('./node_modules/lucide-svelte/dist/', import.meta.url)
  const files = new Map<string, string>()
  for (const index of ['icons/index.js', 'aliases/aliases.js', 'aliases/prefixed.js', 'aliases/suffixed.js']) {
    const text = readFileSync(new URL(index, dist), 'utf8')
    for (const [, name, file] of text.matchAll(/default as (\w+)\s*\}\s*from\s*'[./]*(?:icons\/)?([\w-]+)\.(?:js|svelte)'/g)) {
      files.set(name, file)
    }
  }
  return {
    name: 'only-named-icons',
    enforce: 'post',
    transform(code) {
      if (!code.includes('lucide-svelte')) return
      return {
        code: code.replace(/import\s*\{([^}]*)\}\s*from\s*(['"])lucide-svelte\2;?/g, (all, names: string) => {
          const icons = names.split(',').map((n) => n.trim()).filter(Boolean).map((n) => n.split(/\s+as\s+/))
          if (icons.some(([name]) => !files.has(name))) return all
          return icons.map(([name, as = name]) => `import ${as} from 'lucide-svelte/icons/${files.get(name)}';`).join(' ') + all.replace(/[^\n]/g, '')
        }),
        map: null,
      }
    },
  }
}
