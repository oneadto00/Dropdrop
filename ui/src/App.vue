<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount } from "vue";
import HostBootView from "./views/HostBootView.vue";
import FileTransferView from "./views/FileTransferView.vue";
import ClipboardPeersView from "./views/ClipboardPeersView.vue";
import {
  defaultBridge,
  type BridgeClient,
  type ClipboardIncomingPayload,
  type ClipboardPeer,
  type ClipboardPeersPayload,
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

type ActiveMode = "files" | "clipboard";

const probing = ref(true);
const mode = ref<ActiveMode>("files");
const status = ref<NodeStatus>({
  role: "idle",
  deviceId: "",
  deviceOS: "linux",
});

const selfPeerId = ref("");
const peers = ref<ClipboardPeer[]>([]);
const incomingClip = ref<ClipboardIncomingPayload | null>(null);
const clipNotice = ref("");

let unsubEvents: (() => void) | undefined;

async function syncClipboardChannel(st: NodeStatus) {
  if (st.role === "idle") {
    peers.value = [];
    selfPeerId.value = "";
    incomingClip.value = null;
    mode.value = "files";
    return;
  }
  selfPeerId.value = st.deviceId;
  try {
    const res = await props.bridge.clipboardJoin();
    selfPeerId.value = res.selfPeerId || st.deviceId;
    peers.value = res.peers ?? [];
  } catch {
    // Non-fatal if clipboard stream is temporarily unavailable.
  }
}

async function acceptIncomingClipboard() {
  const msg = incomingClip.value;
  if (!msg) return;
  incomingClip.value = null;
  try {
    await props.bridge.writeClipboard(msg.text);
    clipNotice.value = `已将来自 ${msg.fromLabel} 的内容写入本机剪切板`;
  } catch (err) {
    clipNotice.value =
      err instanceof Error ? err.message : "写入本机剪切板失败";
  }
}

function rejectIncomingClipboard() {
  incomingClip.value = null;
}

onMounted(async () => {
  unsubEvents = props.bridge.onEvent((ev) => {
    if (ev.event === "status") {
      const next = ev.data as NodeStatus;
      status.value = next;
      if (next.role === "idle") {
        void syncClipboardChannel(next);
      }
    } else if (ev.event === "clipboardPeers") {
      const data = ev.data as ClipboardPeersPayload;
      selfPeerId.value = data.selfPeerId || status.value.deviceId;
      peers.value = data.peers ?? [];
    } else if (ev.event === "clipboardIncoming") {
      incomingClip.value = ev.data as ClipboardIncomingPayload;
    }
  });
  try {
    status.value = await props.bridge.boot(800);
    if (status.value.role !== "idle") {
      await syncClipboardChannel(status.value);
    }
  } catch {
    // Stay idle showing the single "启动" button.
  } finally {
    probing.value = false;
  }
});

onBeforeUnmount(() => {
  unsubEvents?.();
  if (status.value.role !== "idle") {
    void props.bridge.clipboardLeave().catch(() => {});
  }
});

async function onConnected(next: NodeStatus) {
  status.value = next;
  await syncClipboardChannel(next);
}

function onStopped(next: NodeStatus) {
  status.value = next;
  void syncClipboardChannel(next);
}
</script>

<template>
  <header>
    <span class="brand">Dropdrop</span>
    <nav
      v-if="status.role !== 'idle'"
      class="mode-switch"
      aria-label="传输模式"
      data-testid="mode-switch"
    >
      <button
        type="button"
        class="mode-btn"
        :class="{ active: mode === 'files' }"
        data-testid="tab-files"
        @click="mode = 'files'"
      >
        文件
      </button>
      <button
        type="button"
        class="mode-btn"
        :class="{ active: mode === 'clipboard' }"
        data-testid="tab-clipboard"
        @click="mode = 'clipboard'"
      >
        剪切板
        <span v-if="peers.length > 0" class="peer-count">{{ peers.length }}</span>
      </button>
    </nav>
  </header>

  <main>
    <HostBootView
      v-if="status.role === 'idle'"
      :bridge="props.bridge"
      :probing="probing"
      @connected="onConnected"
    />
    <FileTransferView
      v-else-if="mode === 'files'"
      :status="status"
      :bridge="props.bridge"
      @stopped="onStopped"
    />
    <ClipboardPeersView
      v-else
      :self-peer-id="selfPeerId || status.deviceId"
      :peers="peers"
      :bridge="props.bridge"
    />

    <p v-if="clipNotice" role="status" data-testid="incoming-clip-notice">
      {{ clipNotice }}
    </p>
  </main>

  <div
    v-if="incomingClip"
    class="modal-backdrop"
    role="dialog"
    aria-modal="true"
    data-testid="write-consent-modal"
  >
    <div class="modal-card">
      <h2>收到来自 {{ incomingClip.fromLabel }} 的剪切板</h2>
      <p>
        共 {{ incomingClip.charCount }} 个字符。是否允许写入本机系统剪切板？（内容未在宿主机缓存）
      </p>
      <div class="actions">
        <button
          type="button"
          class="secondary"
          data-testid="reject-write-btn"
          @click="rejectIncomingClipboard"
        >
          拒绝
        </button>
        <button
          type="button"
          data-testid="confirm-write-btn"
          @click="acceptIncomingClipboard"
        >
          允许并复制
        </button>
      </div>
    </div>
  </div>
</template>
