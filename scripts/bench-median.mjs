// Folds repeated laneshift-bench runs into one file of the same shape: the median of every number, cell by cell.
// usage: node scripts/bench-median.mjs "<load average note>" out.json run1.json run2.json run3.json …
import { readFileSync, writeFileSync } from 'node:fs'

const [load, out, ...files] = process.argv.slice(2)
if (files.length < 3) throw new Error('need a load note, an output file and at least 3 runs')
const runs = files.map((f) => JSON.parse(readFileSync(f, 'utf8')))
const median = (a) => { const s = [...a].sort((x, y) => x - y), m = s.length >> 1; return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2 }
const round = (v) => Math.round(v * 1000) / 1000
// (max - min) / median, as a fraction: 0.2 means the runs were 20% apart.
const spread = (a) => round((Math.max(...a) - Math.min(...a)) / median(a))

const results = runs[0].results.map((row, i) => {
  const cells = runs.map((r) => r.results[i])
  if (cells.some((c) => c.lane !== row.lane || c.via !== row.via || c.concurrency !== row.concurrency)) throw new Error('runs measured different cells')
  const pick = (get) => cells.map(get)
  return {
    ...row,
    requests: Math.round(median(pick((c) => c.requests))),
    errors: cells.reduce((n, c) => n + c.errors, 0),
    rps: round(median(pick((c) => c.rps))),
    latency_ms: Object.fromEntries(Object.keys(row.latency_ms).map((k) => [k, round(median(pick((c) => c.latency_ms[k])))])),
    spread: { rps: spread(pick((c) => c.rps)), p50: spread(pick((c) => c.latency_ms.p50)), p99: spread(pick((c) => c.latency_ms.p99)) },
  }
})

const methodology = { ...runs[0].methodology, summary: `median of ${runs.length} runs, cell by cell (scripts/bench-median.mjs)`, runs: runs.length, load_average: load }
writeFileSync(out, JSON.stringify({ ...runs[0], generated_at: runs.at(-1).generated_at, methodology, results }, null, 2) + '\n')
console.log(`wrote ${out} from ${runs.length} runs`)
