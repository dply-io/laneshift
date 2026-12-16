// node docs/.vitepress/theme/widgets/lib/proxy.check.mjs  (node >= 22.6: type stripping)
import { readFileSync } from 'node:fs'
const { generate } = await import('./proxy.ts')
const cases = JSON.parse(readFileSync(new URL('../../../../../tests/Fixtures/proxy-widget.json', import.meta.url), 'utf8'))
let bad = 0
for (const c of cases) {
  const got = generate(c.routes, c.listen)
  for (const [k, want] of Object.entries(c.out)) if (got[k] !== want) { bad++; console.log(`FAIL ${c.name} ${k}`) }
}
console.log(`${cases.length} cases, ${bad} failures`)
process.exit(bad ? 1 : 0)
