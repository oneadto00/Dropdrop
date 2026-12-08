<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from "vue";
import HostBootView from "./views/HostBootView.vue";
import FileTransferView from "./views/FileTransferView.vue";
import {
  defaultBridge,
  type BridgeClient,
  type NodeStatus,
} from "./bridge/client";

const props = withDefaults(
  defineProps<{
    bridge?: BridgeClient;
  }>(),
  {
    bridge: () => defaultBridge,
  },
);

const probing = ref(true);
const status = ref<NodeStatus>({
  role: "idle",
  deviceId: "",
  deviceOS: "linux",
});

let unsubEvents: (() => void) | undefined;

onMounted(async () => {
  unsubEvents = props.bridge.onEvent((ev) => {
    if (ev.event === "status") {
      status.value = ev.data as NodeStatus;
    }
  });
  try {
    status.value = await props.bridge.boot(800);
  } catch {
    // Stay idle showing the single "启动" button.
  } finally {
    probing.value = false;
  }
});

onBeforeUnmount(() => {
  unsubEvents?.();
});

function onConnected(next: NodeStatus) {
  status.value = next;
}

function onStopped(next: NodeStatus) {
  status.value = next;
}
</script>

<template>
  <header>
    <span class="brand">Dropdrop</span>
  </header>

  <main>
    <HostBootView
      v-if="status.role === 'idle'"
      :bridge="props.bridge"
      :probing="probing"
      @connected="onConnected"
    />
    <FileTransferView
      v-else
      :status="status"
      :bridge="props.bridge"
      @stopped="onStopped"
    />
  </main>
</template>
