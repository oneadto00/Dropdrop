<script setup lang="ts">
import { ref } from "vue";
import {
  defaultBridge,
  type BridgeClient,
  type NodeStatus,
} from "../bridge/client";

const props = withDefaults(
  defineProps<{
    bridge?: BridgeClient;
    probing?: boolean;
  }>(),
  {
    bridge: () => defaultBridge,
    probing: false,
  },
);

const emit = defineEmits<{
  (e: "connected", status: NodeStatus): void;
}>();

const busy = ref(false);
const errorMessage = ref("");
const showFallback = ref(false);
const joinUri = ref("");

async function handleStart() {
  if (busy.value) return;
  busy.value = true;
  errorMessage.value = "";
  try {
    const status = await props.bridge.startHost();
    emit("connected", status);
  } catch (err) {
    errorMessage.value =
      err instanceof Error ? err.message : "启动失败，请检查局域网权限";
  } finally {
    busy.value = false;
  }
}

async function handleManualJoin() {
  if (busy.value || !joinUri.value.trim()) return;
  busy.value = true;
  errorMessage.value = "";
  try {
    const status = await props.bridge.connectJoinUri(joinUri.value.trim());
    emit("connected", status);
  } catch (err) {
    errorMessage.value = err instanceof Error ? err.message : "连接宿主机失败";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section class="boot-stage" aria-label="启动服务">
    <button
      type="button"
      class="choice sender boot-button"
      data-testid="boot-start-btn"
      :disabled="busy || probing"
      @click="handleStart"
    >
      <strong>{{ busy ? "启动中" : "启动" }}</strong>
    </button>

    <p v-if="errorMessage" role="status" class="boot-error">
      {{ errorMessage }}
    </p>

    <div class="boot-fallback">
      <button
        type="button"
        class="link-btn"
        data-testid="toggle-manual-join"
        @click="showFallback = !showFallback"
      >
        {{ showFallback ? "收起手动连接" : "局域网未自动发现？手动连接" }}
      </button>
      <form
        v-if="showFallback"
        class="fallback-form"
        @submit.prevent="handleManualJoin"
      >
        <input
          v-model="joinUri"
          type="text"
          placeholder="粘贴 dropdrop://v2/join?... 地址"
          autocomplete="off"
        />
        <button type="submit" class="secondary" :disabled="busy || !joinUri.trim()">
          连接
        </button>
      </form>
    </div>
  </section>
</template>
