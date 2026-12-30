// The Go package embeds web/dist, so the directory must exist in a fresh
// checkout. Vite empties it on every build.
import { writeFileSync } from 'node:fs'

writeFileSync(new URL('../dist/.gitkeep', import.meta.url), '')
