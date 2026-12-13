<script setup lang="ts">
import { APPS, LANES, LANE_NAMES, pick, setPick } from './pick'
const value = (e: Event) => (e.target as HTMLSelectElement).value
</script>

<template>
  <div class="ls-pick">
    <label>Your app
      <select :value="pick.app" @change="setPick(value($event))">
        <option v-for="(name, id) in APPS" :key="id" :value="id">{{ name }}</option>
      </select>
    </label>
    <label>Lane
      <select :value="pick.lane" @change="setPick(pick.app, value($event))">
        <option v-for="id in LANES[pick.app]" :key="id" :value="id">{{ LANE_NAMES[id] }}</option>
      </select>
    </label>
  </div>
</template>
