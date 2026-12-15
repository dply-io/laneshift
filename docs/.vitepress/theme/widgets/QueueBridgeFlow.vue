<script setup lang="ts">
// Laravel Redis queue layout: list queues:<n>, zset queues:<n>:delayed (score = available_at), zset queues:<n>:reserved (score = reserve expiry).
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { uuid, pretty, sleep } from './kit/util'
import { useLive } from './kit/live'
import { post, type Lane } from './kit/lanes'

// ---- live: push a real job from one lane to another's Redis queue; the worker that runs it writes lane_events (read back via GET /demo/events)
const lv = useLive()
const isLive = computed(() => lv.st.value.mode !== 'simulated')
type Sent = { from: Lane; to: Lane; note: string; at: number; by: string; status: number; ms: number; ranIn?: string; origin?: string; took?: number; waiting: boolean }
const take = ref('')
const sent = ref<Sent[]>([]), LN: Lane[] = ['php', 'rust', 'go']
async function livePush(from: Lane, to: Lane) {
  const note = `${from} → ${to} @${new Date().toLocaleTimeString()} #${Math.random().toString(36).slice(2, 6)}`
  const h = await post(lv.call, from, '/queue', { target: to, note })
  if (!h) { take.value = 'The request failed: the stack did not answer.'; return }
  take.value = h.ok ? `${from} put a job on the queue; waiting for the ${to} worker to run it…` : `The request failed: HTTP ${h.status}, the job was rejected.`
  const row = reactive<Sent>({ from, to, note, at: Date.now(), by: h.lane, status: h.status, ms: h.ms, waiting: h.ok })
  sent.value = [row, ...sent.value].slice(0, 8)
  for (let i = 0; i < 20 && row.waiting; i++) {
    await sleep(700)
    const e = await lv.call('/demo/events'); const ev = (e?.json as any[] | null)?.find((x) => x.payload?.note === note)
    if (ev) { row.ranIn = ev.ran_in; row.origin = ev.origin; row.took = Date.now() - row.at; row.waiting = false }
  }
  row.waiting = false
  if (h.ok) take.value = row.ranIn ? `${from} put the job on the queue and the ${row.ranIn} worker ran it ${row.took}ms later${row.ranIn === to ? '' : ` (you asked for ${to})`}.` : `No worker ran the job within 14 seconds: ${to}'s worker may be stopped.`
}

type Job = { uuid: string; displayName: string; job: string; maxTries: number; data: { commandName: string; lane: string; handler: string; command: string }; attempts: number; id: number }
const queue = ref('default'), delay = ref(0), maxTries = ref(3), failMode = ref<'never' | 'always' | 'once'>('never'), lane = ref<'rust' | 'go'>('rust'), handler = ref('resize_image')
const RETRY_AFTER = 90, BACKOFF = 3
const clock = ref(0), nextId = ref(1), ready = ref<Job[]>([]), delayed = ref<{ at: number; job: Job }[]>([]), reserved = ref<{ at: number; job: Job }[]>([])
const failed = ref<any[]>([]), done = ref<string[]>([]), log = ref<string[]>([]), announce = ref(''), preset = ref('')
const fire = reactive({ push: 0, pop: 0, fail: 0 }), auto = ref(false); let timer: any
const k = computed(() => ({ list: `queues:${queue.value}`, delayed: `queues:${queue.value}:delayed`, reserved: `queues:${queue.value}:reserved` }))
const say = (m: string) => { log.value = [`t=${clock.value}s ${m}`, ...log.value].slice(0, 30); announce.value = m }
const short = (j: Job) => j.uuid.slice(0, 8)

function payload(l: string): Job {
  const id = nextId.value++, data = { id }
  return { uuid: uuid(), displayName: 'ResizeImage', job: 'Laneshift\\Bridge\\RunLaneJob', maxTries: maxTries.value, data: { commandName: 'Laneshift\\Bridge\\RunLaneJob', lane: l, handler: handler.value, command: JSON.stringify(data) }, attempts: 0, id }
}
function push(l: 'rust' | 'go' | 'php') {
  const j = payload(l === 'php' ? lane.value : l); fire.push++
  take.value = `Pushed a job for ${j.data.lane} (${j.data.handler}): ${delay.value > 0 ? `it is delayed and becomes ready in ${delay.value}s` : 'it is waiting in the queue for a worker'}.`
  if (delay.value > 0) { delayed.value.push({ at: clock.value + delay.value, job: j }); say(`${l}: ZADD ${k.value.delayed} ${clock.value + delay.value} ${short(j)}  (available in ${delay.value}s)`) }
  else { ready.value.push(j); say(`${l}: RPUSH ${k.value.list} ${short(j)}`) }
}
function migrate() { // QueueMigration: ZRANGEBYSCORE delayed -inf now -> RPUSH
  const due = delayed.value.filter((d) => d.at <= clock.value); if (!due.length) return
  delayed.value = delayed.value.filter((d) => d.at > clock.value); due.forEach((d) => { ready.value.push(d.job); say(`worker: migrate ${short(d.job)} delayed → list`) })
}
function work() {
  migrate()
  const expired = reserved.value.filter((r) => r.at <= clock.value); expired.forEach((r) => { reserved.value = reserved.value.filter((x) => x !== r); ready.value.push(r.job); say(`worker: reserve of ${short(r.job)} expired after ${RETRY_AFTER}s → back to list`) })
  const j = ready.value.shift(); if (!j) { take.value = delayed.value.length ? 'No job is ready yet: the delayed job waits for its time.' : 'The queue is empty, so the worker had nothing to run.'; return say('worker: LPOP → nil (nothing ready' + (delayed.value.length ? ', delayed jobs wait for their time' : '') + ')') }
  j.attempts++; reserved.value.push({ at: clock.value + RETRY_AFTER, job: j }); fire.pop++
  say(`${j.data.lane}: LPOP ${short(j)}, ZADD ${k.value.reserved} ${clock.value + RETRY_AFTER}, attempts=${j.attempts}`)
  const fails = failMode.value === 'always' || (failMode.value === 'once' && j.attempts === 1)
  reserved.value = reserved.value.filter((r) => r.job !== j)
  if (!fails) { take.value = `The ${j.data.lane} worker ran ${j.data.handler} successfully on attempt ${j.attempts}.`; done.value.unshift(`${short(j)} ${j.data.handler} ok (attempt ${j.attempts})`); say(`${j.data.lane}: handler ${j.data.handler} ok → ZREM reserved`); return }
  if (j.attempts >= j.maxTries) { take.value = `${j.data.handler} failed on attempt ${j.attempts} of ${j.maxTries}, so it was given up on and saved in failed_jobs.`; fire.fail++; failed.value.unshift({ uuid: j.uuid, connection: 'redis', queue: queue.value, payload: JSON.stringify(j), exception: `RuntimeException: ${j.data.handler} failed in ${j.data.lane} lane`, failed_at: new Date().toISOString().replace('T', ' ').slice(0, 19) }); say(`${j.data.lane}: attempt ${j.attempts}/${j.maxTries} failed → INSERT failed_jobs`) }
  else { take.value = `${j.data.handler} failed on attempt ${j.attempts} of ${j.maxTries}; it will be tried again in ${BACKOFF}s.`; delayed.value.push({ at: clock.value + BACKOFF, job: j }); say(`${j.data.lane}: attempt ${j.attempts}/${j.maxTries} failed → release, ZADD delayed +${BACKOFF}s`) }
}
const advance = (s: number) => { const n = delayed.value.length; clock.value += s; migrate(); const m = n - delayed.value.length; take.value = `The clock moved ${s}s to t=${clock.value}s.` + (m ? ` ${m} delayed job${m > 1 ? 's are' : ' is'} now ready to run.` : '') }
function toggleAuto() { auto.value = !auto.value; clearInterval(timer); if (auto.value) timer = setInterval(() => { clock.value++; work() }, 1000) }
const presets = [
  { id: 'ok', label: 'happy path', d: 0, f: 'never' }, { id: 'delay', label: 'delayed 10s', d: 10, f: 'never' },
  { id: 'retry', label: 'fails once, retries', d: 0, f: 'once' }, { id: 'dead', label: 'always fails → failed_jobs', d: 0, f: 'always' },
]
function usePreset(p: any) { reset(); preset.value = p.id; delay.value = p.d; failMode.value = p.f; push('rust') }
function reset() { clearInterval(timer); auto.value = false; clock.value = 0; nextId.value = 1; ready.value = []; delayed.value = []; reserved.value = []; failed.value = []; done.value = []; log.value = []; take.value = ''; delay.value = 0; failMode.value = 'never'; maxTries.value = 3; queue.value = 'default'; preset.value = '' }
onBeforeUnmount(() => clearInterval(timer))
const sample = computed(() => pretty(ready.value[0] ?? delayed.value[0]?.job ?? reserved.value[0]?.job ?? payload(lane.value)))
const sql = computed(() => failed.value.length ? failed.value.map((f) => `INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at)\nVALUES ('${f.uuid}', 'redis', '${f.queue}', '${f.payload.replace(/'/g, "''")}', '${f.exception}', '${f.failed_at}');`).join('\n') : '-- no failed jobs yet')
const code = computed(() => `// push from a lane (Rust)\nQueue::push("${queue.value}", "ResizeImage", "${handler.value}", json!({"id": 1}), ${delay.value ? `Some(Duration::from_secs(${delay.value}))` : 'None'}).await?;\n\n// the payload Redis receives\n${sample.value}`)
</script>

<template>
  <WidgetFrame title="Send a job from one lane to another" :goal="isLive ? 'Press a cell such as “rust → go”: one lane puts a job on the queue and the other lane\'s worker runs it. Look at which lane ran it.' : 'Push a job, then press “work()” to run it. Try the scenarios to see a delayed job, a retry, and a job that fails for good.'" :announce="announce" :live="lv.st.value" @reset="reset">
    <template v-if="isLive">
      <p class="wg-hint">Pick who pushes and which lane's worker should run it. The job really goes into Redis (<code>queues:default</code> for php, <code>queues:rust</code> / <code>queues:go</code>), the target worker runs <code>record_event</code> and inserts a <code>lane_events</code> row, which this page reads back.</p>
      <table class="wg-kv" style="border-collapse:separate;border-spacing:6px"><thead><tr><th class="wg-label">push from ↓ / run in →</th><th v-for="t in LN" :key="t"><LanePill :lane="t" /></th></tr></thead>
        <tbody><tr v-for="f in LN" :key="f"><td><LanePill :lane="f" /></td><td v-for="t in LN" :key="t"><button type="button" class="wg-btn sm" :data-lane="t" @click="livePush(f, t)">{{ f }} → {{ t }}</button></td></tr></tbody></table>
      <Takeaway :text="take" />
      <div class="wg-log" aria-label="real jobs" style="max-height:none">
        <div v-for="r in sent" :key="r.note"><LanePill :lane="r.by as any" /> POST /lane/{{ r.from }}/queue <span class="wg-dim">{{ r.status }} · {{ r.ms }}ms</span> → <span v-if="r.waiting" class="wg-warn">waiting for a worker…</span><template v-else-if="r.ranIn">ran in <LanePill :lane="r.ranIn as any" /> <span class="wg-ok">after {{ r.took }}ms</span> <span class="wg-dim">sent by {{ r.origin }} · “{{ r.note }}”</span></template><span v-else class="wg-bad">{{ r.status >= 400 ? 'rejected' : 'no worker picked it up in 14s' }}</span></div>
        <span v-if="!sent.length" class="wg-dim">press a cell, e.g. rust → go.</span>
      </div>
    </template>
    <template v-else>
    <Presets v-model="preset" :items="presets" label="scenario" @pick="usePreset($event as any)" />
    <div class="wg-row">
      <label class="wg-label" for="qb-q">queue</label><input id="qb-q" v-model="queue" class="wg-input" style="width:110px" spellcheck="false" />
      <label class="wg-label" for="qb-h">handler</label><input id="qb-h" v-model="handler" class="wg-input" style="width:130px" spellcheck="false" />
      <label class="wg-label" for="qb-d">delay</label><input id="qb-d" v-model.number="delay" type="number" min="0" max="120" class="wg-input" style="width:70px" />s
      <label class="wg-label" for="qb-t">tries</label><input id="qb-t" v-model.number="maxTries" type="number" min="1" max="6" class="wg-input" style="width:64px" />
      <label class="wg-label" for="qb-f">outcome</label>
      <Select id="qb-f" v-model="failMode"><option value="never">succeeds</option><option value="once">fails once</option><option value="always">always fails</option></Select>
    </div>
    <div class="wg-flow stack">
      <LaneBox lane="php" title="producers" sub="addressed to a lane via data.lane"><div class="wg-row" style="margin-top:6px"><button class="wg-btn sm" data-lane="rust" @click="push('rust')">push → rust</button><button class="wg-btn sm" data-lane="go" @click="push('go')">push → go</button><button class="wg-btn sm" data-lane="php" @click="push('php')">dispatch (php)</button></div></LaneBox>
      <PacketLine lane="redis" :on="ready.length + delayed.length > 0" :fire="fire.push" label="RPUSH / ZADD" />
      <LaneBox lane="redis" title="redis" :on="ready.length + delayed.length + reserved.length > 0">
        <div style="margin-top:4px;font-size:11px;display:grid;gap:2px"><span>LLEN {{ k.list }} <b class="wg-ok" style="display:inline">{{ ready.length }}</b> <span class="wg-dim">{{ ready.map(short).join(' ') }}</span></span><span>ZCARD …:delayed <b class="wg-warn" style="display:inline">{{ delayed.length }}</b> <span class="wg-dim">{{ delayed.map((d) => short(d.job) + '@' + d.at).join(' ') }}</span></span><span>ZCARD …:reserved <b style="display:inline">{{ reserved.length }}</b></span></div>
      </LaneBox>
      <PacketLine lane="rust" rev :on="done.length > 0" :fire="fire.pop" label="LPOP" />
      <LaneBox lane="rust" title="workers" :sub="`rust + go · ${done.length} done`"><div class="wg-row" style="margin-top:6px"><button class="wg-btn sm" @click="work">work()</button><button class="wg-btn sm" @click="advance(1); work()">+1s &amp; work</button><button class="wg-btn sm" @click="advance(10)">+10s</button><button class="wg-btn sm" :aria-pressed="auto" @click="toggleAuto">auto 1×</button></div></LaneBox>
    </div>
    <Takeaway :text="take" />
    <div class="wg-hint">clock t={{ clock }}s · reserve expires after {{ RETRY_AFTER }}s · retry backoff {{ BACKOFF }}s</div>
    <div class="wg-two">
      <div class="wg-log" aria-label="event log"><div v-for="(m, i) in log" :key="i + m" :class="{ 'wg-bad': m.includes('failed_jobs'), 'wg-ok': m.includes('ok') }"><Hl lang="log" :text="m" /></div><span v-if="!log.length" class="wg-dim">push a job, then press work().</span></div>
      <CodeOut :code="failed.length ? sql : code" :file="failed.length ? 'failed_jobs' : 'payload'" copy-label="copy" />
    </div>
    </template>
  </WidgetFrame>
</template>
