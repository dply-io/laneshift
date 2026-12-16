<script setup lang="ts">
// Online: Laneshift\Proxy\Generator and RouteMap::exportJson() on the PHP lane. Offline: the same, ported to JS line for line.
import { computed, ref } from 'vue'
import { useServer } from './kit/live'
import { generate, LANES, PHP, type Route } from './lib/proxy'

const DEFAULT = `/search*      rust
/export/*     go    GET,POST
/api/v2/*     rust  GET shadow`
const text = ref(DEFAULT), listen = ref('127.0.0.1:8080'), tab = ref('proxy'), preset = ref('')
const presets = [
  { id: 'default', label: 'default map', t: DEFAULT },
  { id: 'one', label: 'one prefix', t: '/search*   rust' },
  { id: 'glob', label: 'mid-path glob', t: '/users/*/export   go   GET\n/search*   rust' },
  { id: 'none', label: 'no routes', t: '' },
]
const parsed = computed(() => {
  const routes: Route[] = [], errors: string[] = []
  text.value.split('\n').forEach((raw, i) => {
    const l = raw.replace(/#.*/, '').trim(); if (!l) return
    const [path, lane, ...rest] = l.split(/\s+/)
    if (!path.startsWith('/') && !path.startsWith('*')) return errors.push(`line ${i + 1}: path must start with / or *`)
    if (!LANES[lane]) return errors.push(`line ${i + 1}: lane must be rust or go`)
    const r: any = { path, lane }
    for (const x of rest) x === 'shadow' ? (r.shadow = true) : (r.methods = x.toUpperCase().split(','))
    routes.push(r)
  })
  return { routes, errors }
})
type Target = 'caddy' | 'nginx' | 'traefik' | 'apache'
const srv = useServer<Record<Target | 'config', string>>(() => '/lane/php/widgets/proxy', () => ({ listen: listen.value, routes: parsed.value.routes }))
const local = computed(() => generate(parsed.value.routes, listen.value))
const pick = (k: Target | 'config') => (srv.offline.value ? local.value[k] : srv.data.value?.[k] ?? '')
const proxyCmd = computed(() => `# storage/laneshift/config.json  (php artisan laneshift:export-config)\n${pick('config')}\n# run\nlaneshift-proxy -config storage/laneshift/config.json -listen ${listen.value} -php ${PHP}\n`)
const tabs = computed(() => [
  { id: 'proxy', label: 'laneshift-proxy', lane: 'proxy', code: proxyCmd.value },
  { id: 'caddy', label: 'Caddyfile', code: pick('caddy') },
  { id: 'nginx', label: 'nginx', code: pick('nginx') },
  { id: 'traefik', label: 'traefik', code: pick('traefik') },
  { id: 'apache', label: 'apache', code: pick('apache') },
])
const shadowWarn = computed(() => parsed.value.routes.some((r) => r.shadow))
const touched = ref(false)
const tip = computed(() => {
  if (!touched.value) return ''
  if (srv.error.value) return `The request failed: ${srv.error.value}. Showing the browser's own copy of the config.`
  const n = parsed.value.routes.length, e = parsed.value.errors.length
  const t = tabs.value.find((x) => x.id === tab.value)?.label
  const bad = e ? ` ${e} line${e > 1 ? 's' : ''} could not be read and ${e > 1 ? 'were' : 'was'} skipped.` : ''
  return (n ? `Generated a ${t} config for ${n} route${n > 1 ? 's' : ''}, listening on ${listen.value}; anything that matches no route goes to PHP.` : `No routes, so the ${t} config sends everything to PHP.`) + bad
})
const reset = () => { touched.value = false; text.value = DEFAULT; listen.value = '127.0.0.1:8080'; tab.value = 'proxy'; preset.value = '' }
const ann = computed(() => `${parsed.value.routes.length} routes, ${tab.value} config updated`)
</script>

<template>
  <WidgetFrame title="Turn a route list into proxy config" goal="Edit the list of routes, one per line, and the proxy settings below rewrite themselves. Pick a tab to see the same routes in another proxy's format."  :live="srv.st.value" :announce="ann" @reset="reset">
    <Presets v-model="preset" :items="presets" label="map" @pick="(p: any) => ((touched = true), (text = presets.find((x) => x.id === p.id)!.t))" />
    <div class="wg-two">
      <div style="min-width:0">
        <label class="wg-label" for="pg-rules">routes (path lane [METHODS] [shadow])</label>
        <CodeEdit id="pg-rules" v-model="text" lang="routes" rows="5" @input="touched = true" />
        <p v-for="e in parsed.errors" :key="e" class="wg-bad wg-hint">{{ e }}</p>
      </div>
      <div style="min-width:0">
        <label class="wg-label" for="pg-listen">proxy.listen</label>
        <input id="pg-listen" v-model="listen" class="wg-input" style="width:100%" spellcheck="false" @input="touched = true" />
        <div class="wg-lanes"><LaneBox lane="rust" sub=":7001" on /><LaneBox lane="go" sub=":7002" on /><LaneBox lane="php" sub=":8000" on /></div>
        <p v-if="shadowWarn" class="wg-warn wg-hint">shadow requests exist only in laneshift-proxy; Caddy, Nginx, Traefik and Apache ignore them.</p>
      </div>
    </div>
    <p v-if="srv.error.value" class="wg-bad wg-hint">{{ srv.error.value }}</p>
    <Takeaway :text="tip" />
    <div style="min-width:0;overflow-x:auto"><CodeOut v-model="tab" :tabs="tabs" copy-label="copy config" @update:model-value="touched = true" /></div>
  </WidgetFrame>
</template>
