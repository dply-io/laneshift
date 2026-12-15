<script setup lang="ts">
// Online: the output of Laneshift\Compose\Generator on the PHP lane. Offline: a line-for-line JS port (checked against PHP).
import { computed, reactive, ref } from 'vue'
import { generate, COMPOSE } from './lib/compose.ts'
import { useServer } from './kit/live'

const init = () => ({ rust: true, go: true, local: true, listen: '0.0.0.0:8080', rustPort: 7001, goPort: 7002, rustDir: 'lanes/rust', rustBin: 'reports', goDir: 'lanes/go' })
const s = reactive(init())
const preset = ref('')
const tab = ref(COMPOSE)
const fire = ref(1)
const presets = [
  { id: 'php', label: 'php only' }, { id: 'rust', label: 'php + rust' }, { id: 'both', label: 'php + rust + go' }, { id: 'remote', label: 'published proxy (no ./proxy dir)' },
]
function pick(p: { id: string }) {
  touched.value = true
  preset.value = p.id
  Object.assign(s, init())
  if (p.id === 'php') { s.rust = false; s.go = false }
  if (p.id === 'rust') s.go = false
  if (p.id === 'remote') s.local = false
  fire.value++
}
function reset() { touched.value = false; Object.assign(s, init()); preset.value = ''; tab.value = COMPOSE; fire.value++ }
const body = () => ({
  listen: s.listen || '0.0.0.0:8080', local: s.local,
  lanes: { ...(s.rust ? { rust: { port: Number(s.rustPort) || 7001, bin: s.rustBin || 'lane' } } : {}), ...(s.go ? { go: { port: Number(s.goPort) || 7002 } } : {}) },
})
const srv = useServer<{ files: Record<string, string> }>(() => '/lane/php/widgets/compose', body)
const files = computed<Record<string, string>>(() => {
  if (!srv.offline.value) return srv.data.value?.files ?? {}
  const lanes: Record<string, any> = {}
  if (s.rust) lanes.rust = { dir: s.rustDir || 'lanes/rust', bin: s.rustBin || 'lane', port: Number(s.rustPort) || 7001 }
  if (s.go) lanes.go = { dir: s.goDir || 'lanes/go', port: Number(s.goPort) || 7002 }
  return generate(lanes, s.local, s.listen || '0.0.0.0:8080')
})
const tabs = computed(() => Object.keys(files.value).sort((a, b) => (a === COMPOSE ? -1 : b === COMPOSE ? 1 : a.localeCompare(b))).map((p) => ({
  id: p, label: p === COMPOSE ? 'compose.yml' : p.replace('docker/', '').replace('.Dockerfile', ''), lane: p.includes('rust') ? 'rust' : p.includes('go') ? 'go' : p.includes('php') ? 'php' : p === COMPOSE ? undefined : 'proxy', code: files.value[p],
})))
const cur = computed(() => (tabs.value.some((t) => t.id === tab.value) ? tab.value : COMPOSE))
const all = computed(() => Object.entries(files.value).map(([p, src]) => `# --- ${p}\n${src}`).join('\n'))
const done = ref('')
async function copyAll() { try { await navigator.clipboard.writeText(all.value); done.value = 'copied' } catch { done.value = 'press ⌘C' } setTimeout(() => (done.value = ''), 1600) }
const touched = ref(false)
const tip = computed(() => {
  if (!touched.value) return ''
  if (srv.error.value) return `The request failed: ${srv.error.value}. Showing the browser's own copy.`
  const n = Object.keys(files.value).length
  if (!n) return 'Nothing was generated yet.'
  const l = ['PHP', ...(s.rust ? ['Rust'] : []), ...(s.go ? ['Go'] : [])]
  return `Generated ${n} file${n > 1 ? 's' : ''} for ${l.join(' + ')}: ${s.local ? 'the proxy is built from ./proxy' : 'the proxy comes from the published image'}, and it listens on ${s.listen || '0.0.0.0:8080'}.`
})
const ann = computed(() => `${Object.keys(files.value).length} files: ${Object.keys(files.value).join(', ')}`)
</script>

<template>
  <WidgetFrame title="Generate a Docker setup for your lanes" goal="Tick the lanes you want and the Docker files below update. Pick a file tab to read it, or copy them all."  :live="srv.st.value" :announce="ann" @reset="reset">
    <Presets v-model="preset" :items="presets" label="stack" @pick="pick" />
    <div class="wg-row">
      <label class="wg-check"><input v-model="s.rust" type="checkbox" @change="fire++; touched = true" /> <LanePill lane="rust" /> lane</label>
      <label class="wg-check"><input v-model="s.go" type="checkbox" @change="fire++; touched = true" /> <LanePill lane="go" /> lane</label>
      <label class="wg-check"><input v-model="s.local" type="checkbox" @change="fire++; touched = true" /> build proxy from <code>./proxy</code></label>
    </div>
    <div class="wg-row">
      <label class="wg-label" for="cg-listen">listen</label><input id="cg-listen" v-model="s.listen" class="wg-input" style="width:150px" spellcheck="false" @input="touched = true" />
      <template v-if="s.rust"><label class="wg-label" for="cg-rp">rust port</label><input id="cg-rp" v-model="s.rustPort" class="wg-input" style="width:80px" inputmode="numeric" />
        <label class="wg-label" for="cg-rb">cargo bin</label><input id="cg-rb" v-model="s.rustBin" class="wg-input" style="width:110px" spellcheck="false" /></template>
      <template v-if="s.go"><label class="wg-label" for="cg-gp">go port</label><input id="cg-gp" v-model="s.goPort" class="wg-input" style="width:80px" inputmode="numeric" /></template>
    </div>
    <div class="wg-flow stack" aria-label="topology">
      <LaneBox lane="proxy" title="proxy" :sub="s.listen + ' → :8080'" on />
      <PacketLine lane="proxy" on :fire="fire" />
      <div style="flex:3 1 0;display:grid;gap:6px">
        <div class="wg-lanes">
          <LaneBox lane="php" sub="php:8000" on />
          <LaneBox lane="rust" :sub="`rust:${s.rustPort}`" :on="s.rust" :off="!s.rust" />
          <LaneBox lane="go" :sub="`go:${s.goPort}`" :on="s.go" :off="!s.go" />
        </div>
        <LaneBox lane="redis" sub="redis:6379" on />
      </div>
    </div>
    <p v-if="srv.error.value" class="wg-bad wg-hint">{{ srv.error.value }}</p>
    <Takeaway :text="tip" />
    <div v-if="tabs.length" style="min-width:0;overflow-x:auto"><CodeOut v-model="tab" :tabs="tabs" :copy-label="'copy ' + (cur === COMPOSE ? 'compose' : 'file')" /></div>
    <div class="wg-row">
      <button type="button" class="wg-btn primary" @click="copyAll">{{ done || 'copy all as --stdout' }}</button>
      <span class="wg-hint">then <code>docker compose -f {{ COMPOSE }} up --build</code> → http://localhost:8080</span>
    </div>
  </WidgetFrame>
</template>
