// Adds every t('...') key found in src to en.json and drops unused ones.
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const files = readdirSync('src', { recursive: true }).filter((f) => f.endsWith('.tsx'))
const keys = new Set()
for (const f of files) {
    for (const m of readFileSync(join('src', f), 'utf8').matchAll(/\bt\('((?:[^'\\]|\\.)*)'/g)) {
        keys.add(m[1].replace(/\\'/g, "'"))
    }
}
const path = 'src/locales/en.json'
const old = JSON.parse(readFileSync(path, 'utf8'))
const out = Object.fromEntries([...keys].sort().map((k) => [k, old[k] ?? k]))
writeFileSync(path, JSON.stringify(out, null, 2) + '\n')
