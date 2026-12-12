<script setup>
import { computed, ref } from 'vue';
import { Deferred, router, useForm, usePage } from '@inertiajs/vue3';

const props = defineProps({
    lane: String,
    base: String,
    items: Array,
    total: Number,
    server_time: String,
    stats: Object,
    served_ms: Number,
    old: Object,
    auth: Object,
    errors: Object,
});
const page = usePage();
const form = useForm({ name: props.old?.name ?? '', qty: props.old?.qty ?? 1 });
const roundTrip = ref(null);
const reloads = ref(0);
const lanes = [
    ['php', '/lane/php/inertia'],
    ['rust', '/lane/rust/inertia'],
    ['go', '/lane/go/inertia'],
    // only when run.sh started the AdonisJS lane (lane-switch.js lists what the proxy knows)
    ...(props.lane === 'node' || window.laneshiftLanes?.includes('node') ? [['node', '/lane/node/inertia']] : []),
    ...(props.lane === 'rails' || window.laneshiftLanes?.includes('rails') ? [['rails', '/lane/rails/inertia']] : []),
];
const flash = computed(() => page.flash?.toast);

function submit() {
    const t = performance.now();
    form.post(`${props.base}/items`, { onFinish: () => (roundTrip.value = Math.round(performance.now() - t)) });
}
function partial() {
    const t = performance.now();
    reloads.value++;
    router.reload({ only: ['server_time'], onFinish: () => (roundTrip.value = Math.round(performance.now() - t)) });
}
</script>

<template>
    <div>
        <div class="card" role="status">
            <span class="badge" :class="lane">{{ lane }}</span> answered by the <b>{{ lane }}</b> lane
            <span class="mut">· handler {{ served_ms.toFixed(2) }} ms<template v-if="roundTrip !== null"> · browser round trip {{ roundTrip }} ms</template></span>
        </div>
        <!-- plain links: a full load, so the header and footer badge belong to the lane you went to -->
        <nav class="row pills" aria-label="Lane">
            <a v-for="[l, href] in lanes" :key="l" :href="href" class="pill" :class="l" :aria-current="l === lane ? 'true' : undefined">{{ l }}</a>
            <span class="mut">same page, same props, {{ lanes.length }} servers</span>
        </nav>

        <p class="mut">
            <template v-if="auth.user">signed in as <b>{{ auth.user.email }}</b></template>
            <template v-else>guest (<a href="/login">log in</a> to see <code>auth.user</code> from the shared session)</template>
        </p>

        <div v-if="flash" class="flash" role="status">{{ flash }}</div>

        <form class="card" @submit.prevent="submit" novalidate>
            <div class="row">
                <label>Name <input v-model="form.name" :aria-invalid="!!errors.name" autocomplete="off" /></label>
                <label>Qty <input v-model="form.qty" type="number" :aria-invalid="!!errors.qty" /></label>
                <button :disabled="form.processing">Add item</button>
            </div>
            <p v-if="errors.name" class="err">{{ errors.name }}</p>
            <p v-if="errors.qty" class="err">{{ errors.qty }}</p>
        </form>

        <h2>Items <span class="mut">({{ total }}, shared through Redis by every lane)</span></h2>
        <ul class="card">
            <li v-for="i in items" :key="i.id">{{ i.name }} × {{ i.qty }} <span class="mut">added by {{ i.lane }}</span></li>
            <li v-if="!items.length" class="mut">nothing yet</li>
        </ul>

        <h2>Partial reload</h2>
        <div class="row">
            <button @click="partial" type="button" class="alt">reload only <code>server_time</code></button>
            <span class="mut">{{ reloads }}×</span> <code>{{ server_time }}</code>
        </div>

        <h2>Deferred prop</h2>
        <Deferred data="stats">
            <template #fallback><p class="mut">loading stats…</p></template>
            <p>items added per lane: <code>{{ JSON.stringify(stats.by_lane) }}</code></p>
        </Deferred>
    </div>
</template>
