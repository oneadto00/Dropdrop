<script setup lang="ts">
import { ref, computed, watch } from "vue";
import {
  defaultBridge,
  type BridgeClient,
  type ClipboardPeer,
  type DeviceOS,
} from "../bridge/client";

const props = withDefaults(
  defineProps<{
    selfPeerId: string;
    peers: ClipboardPeer[];
    bridge?: BridgeClient;
  }>(),
  {
    bridge: () => defaultBridge,
  },
);

const selectedPeerId = ref("");
const showReadConsent = ref(false);
const busy = ref(false);
const message = ref("");

const osMeta: Record<DeviceOS, { title: string; badge: string }> = {
  windows: { title: "Windows", badge: "WIN" },
  macos: { title: "macOS", badge: "MAC" },
  ios: { title: "iOS", badge: "iOS" },
  android: { title: "Android", badge: "AND" },
  linux: { title: "Linux", badge: "LNX" },
};

const otherPeers = computed(() =>
  props.peers.filter((p) => p.peerId !== props.selfPeerId),
);

const selectedPeer = computed(() =>
  otherPeers.value.find((p) => p.peerId === selectedPeerId.value),
);

watch(otherPeers, (list) => {
  if (
    selectedPeerId.value &&
    !list.some((p) => p.peerId === selectedPeerId.value)
  ) {
    selectedPeerId.value = "";
    showReadConsent.value = false;
  }
});

function selectPeer(peer: ClipboardPeer) {
  if (peer.peerId === props.selfPeerId || busy.value) return;
  selectedPeerId.value = peer.peerId;
  message.value = "";
}

function requestSend() {
  if (!selectedPeer.value || busy.value) return;
  message.value = "";
  showReadConsent.value = true;
}

function cancelReadConsent() {
  showReadConsent.value = false;
}

async function confirmReadAndSend() {
  const target = selectedPeer.value;
  if (!target || busy.value) return;
  showReadConsent.value = false;
  busy.value = true;
  message.value = "";

  try {
    const clip = await props.bridge.readClipboard();
    if (!clip.text) {
      message.value = "本机剪切板为空";
      return;
    }
    await props.bridge.clipboardSend(target.peerId, clip.text);
    message.value = `已定向发送剪切板给 ${target.label}`;
  } catch (err) {
    message.value =
      err instanceof Error ? err.message : "发送剪切板失败，请确认对方在线";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section class="clip-stage" aria-label="在线设备剪切板">
    <h1>定向剪切板</h1>
    <p class="clip-hint">
      必须先选择唯一在线目标设备，仅该设备会收到弹窗提醒（宿主机零留存）
    </p>

    <div class="peer-grid" data-testid="peer-grid">
      <button
        v-for="peer in props.peers"
        :key="peer.peerId"
        type="button"
        class="peer-card"
        :class="{
          self: peer.peerId === props.selfPeerId,
          selected: peer.peerId === selectedPeerId,
        }"
        :data-testid="`peer-card-${peer.peerId}`"
        :data-os="peer.deviceOS"
        :disabled="peer.peerId === props.selfPeerId || busy"
        @click="selectPeer(peer)"
      >
        <span class="os-badge">{{ osMeta[peer.deviceOS]?.badge ?? "DEV" }}</span>
        <strong>{{ peer.label }}</strong>
        <small>
          {{
            peer.peerId === props.selfPeerId
              ? "本机在线"
              : peer.peerId === selectedPeerId
                ? "已选中目标"
                : osMeta[peer.deviceOS]?.title ?? peer.deviceOS
          }}
        </small>
      </button>
    </div>

    <p v-if="otherPeers.length === 0" class="empty-peers" data-testid="no-other-peers">
      当前暂无其他在线设备，请在另一台设备打开 Dropdrop
    </p>

    <div class="clip-footer">
      <button
        type="button"
        data-testid="send-clipboard-btn"
        :disabled="!selectedPeer || busy"
        @click="requestSend"
      >
        {{
          busy
            ? "正在发送…"
            : selectedPeer
              ? `发送本机剪切板给 ${selectedPeer.label}`
              : "请先选择一台在线目标设备"
        }}
      </button>
    </div>

    <p v-if="message" role="status" data-testid="clipboard-status">
      {{ message }}
    </p>

    <div
      v-if="showReadConsent && selectedPeer"
      class="modal-backdrop"
      role="dialog"
      aria-modal="true"
      data-testid="read-consent-modal"
    >
      <div class="modal-card">
        <h2>允许读取本机剪切板？</h2>
        <p>
          将读取当前系统剪切板内容，并<strong>仅定向发送给 {{ selectedPeer.label }}</strong>，其余在线设备不会收到任何通知。
        </p>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            data-testid="cancel-read-btn"
            @click="cancelReadConsent"
          >
            拒绝
          </button>
          <button
            type="button"
            data-testid="confirm-read-send-btn"
            @click="confirmReadAndSend"
          >
            允许并发送
          </button>
        </div>
      </div>
    </div>
  </section>
</template>
