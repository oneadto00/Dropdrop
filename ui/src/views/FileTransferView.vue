<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from "vue";
import QRCode from "qrcode";
import {
  defaultBridge,
  type BridgeClient,
  type NodeStatus,
  type PickedFile,
  type ProgressEventData,
  type SavedFile,
  type SendTicket,
} from "../bridge/client";
import { formatBytes } from "../format-bytes";

const props = withDefaults(
  defineProps<{
    status: NodeStatus;
    bridge?: BridgeClient;
  }>(),
  {
    bridge: () => defaultBridge,
  },
);

const emit = defineEmits<{
  (e: "stopped", status: NodeStatus): void;
}>();

type SubView = "home" | "send" | "receive";
const subView = ref<SubView>("home");
const busy = ref(false);
const message = ref("");

// Send state
const pickedFiles = ref<PickedFile[]>([]);
const sendPercent = ref(0);
const ticket = ref<SendTicket | null>(null);
const pickupQrSvg = ref("");
const remainingSec = ref(0);

// Receive state
const codeInput = ref("");
const recvBytes = ref(0);
const savedFiles = ref<SavedFile[]>([]);

// Host join QR modal (optional AP-isolation fallback)
const showHostQr = ref(false);
const hostQrSvg = ref("");

let countdownTimer: ReturnType<typeof setInterval> | undefined;
let unsubEvents: (() => void) | undefined;

const totalPickedBytes = computed(() =>
  pickedFiles.value.reduce((acc, f) => acc + f.size, 0),
);

function startCountdown(expiresAtUnixMs: number) {
  clearInterval(countdownTimer);
  const update = () => {
    const diff = Math.max(0, Math.ceil((expiresAtUnixMs - Date.now()) / 1000));
    remainingSec.value = diff;
    if (diff === 0) {
      clearInterval(countdownTimer);
    }
  };
  update();
  countdownTimer = setInterval(update, 1000);
}

function goHome() {
  subView.value = "home";
  message.value = "";
  ticket.value = null;
  pickupQrSvg.value = "";
  pickedFiles.value = [];
  savedFiles.value = [];
  codeInput.value = "";
  sendPercent.value = 0;
  recvBytes.value = 0;
  clearInterval(countdownTimer);
}

async function handlePickFiles() {
  if (busy.value) return;
  message.value = "";
  try {
    const res = await props.bridge.pickFiles();
    if (res.files && res.files.length > 0) {
      pickedFiles.value = res.files;
    }
  } catch (err) {
    message.value = err instanceof Error ? err.message : "选择文件失败";
  }
}

async function handleSendFiles() {
  if (busy.value || pickedFiles.value.length === 0) return;
  busy.value = true;
  message.value = "";
  sendPercent.value = 0;
  try {
    const res = await props.bridge.sendFiles(
      pickedFiles.value.map((f) => f.path),
    );
    ticket.value = res;
    sendPercent.value = 100;
    pickupQrSvg.value = await QRCode.toString(res.pickupUri, {
      type: "svg",
      margin: 1,
      width: 196,
    });
    startCountdown(res.expiresAtUnixMs);
  } catch (err) {
    message.value = err instanceof Error ? err.message : "加密发送失败";
  } finally {
    busy.value = false;
  }
}

function normalizeCode(ev: Event) {
  const input = ev.target as HTMLInputElement;
  codeInput.value = input.value.replace(/\D/g, "").slice(0, 6);
  input.value = codeInput.value;
}

async function handleReceiveByCode() {
  if (busy.value || codeInput.value.length !== 6) return;
  busy.value = true;
  message.value = "";
  savedFiles.value = [];
  recvBytes.value = 0;
  try {
    const res = await props.bridge.receiveByCode(codeInput.value);
    savedFiles.value = res.saved ?? [];
    codeInput.value = "";
  } catch (err) {
    message.value = err instanceof Error ? err.message : "提取失败";
  } finally {
    busy.value = false;
  }
}

async function handleScanQr() {
  if (busy.value) return;
  message.value = "";
  try {
    const scan = await props.bridge.scanQr();
    if (scan.unsupported) {
      message.value = "当前设备不支持摄像头扫码，请输入 6 位取件码";
      return;
    }
    if (scan.cancelled || !scan.uri) return;
    busy.value = true;
    recvBytes.value = 0;
    const res = await props.bridge.receiveByQr(scan.uri);
    savedFiles.value = res.saved ?? [];
  } catch (err) {
    message.value = err instanceof Error ? err.message : "扫码提取失败";
  } finally {
    busy.value = false;
  }
}

async function toggleHostQr() {
  showHostQr.value = !showHostQr.value;
  if (showHostQr.value && props.status.joinUri && !hostQrSvg.value) {
    hostQrSvg.value = await QRCode.toString(props.status.joinUri, {
      type: "svg",
      margin: 1,
      width: 168,
    });
  }
}

async function handleStopHost() {
  if (busy.value) return;
  busy.value = true;
  try {
    const next = await props.bridge.stop();
    emit("stopped", next);
  } catch (err) {
    message.value = err instanceof Error ? err.message : "停止服务失败";
  } finally {
    busy.value = false;
  }
}

onMounted(() => {
  unsubEvents = props.bridge.onEvent((ev) => {
    if (ev.event === "progress") {
      const p = ev.data as ProgressEventData;
      if (p.direction === "send" && p.totalBytes > 0) {
        sendPercent.value = Math.min(
          100,
          Math.floor((100 * p.transferredBytes) / p.totalBytes),
        );
      } else if (p.direction === "receive") {
        recvBytes.value = p.transferredBytes;
      }
    }
  });
});

onBeforeUnmount(() => {
  clearInterval(countdownTimer);
  unsubEvents?.();
});
</script>

<template>
  <section v-if="subView === 'home'" class="home" aria-label="文件传输">
    <nav class="choices" aria-label="文件传输操作">
      <button
        type="button"
        class="choice sender"
        data-testid="choice-send"
        @click="subView = 'send'"
      >
        <span class="direction" aria-hidden="true">↑</span>
        <strong>发送</strong>
      </button>
      <button
        type="button"
        class="choice receiver"
        data-testid="choice-receive"
        @click="subView = 'receive'"
      >
        <span class="direction" aria-hidden="true">↓</span>
        <strong>接收</strong>
      </button>
    </nav>
  </section>

  <section v-else-if="subView === 'send'" class="subpage">
    <button type="button" class="link-btn back" @click="goHome">← 返回</button>
    <h1>发送文件</h1>

    <div v-if="ticket" class="panel" data-testid="send-ticket-panel">
      <h2>取件码（单次取完即焚）</h2>
      <output class="code" data-testid="pickup-code">{{ ticket.code }}</output>
      <div
        v-if="pickupQrSvg"
        class="qr-box"
        data-testid="pickup-qr"
        v-html="pickupQrSvg"
      ></div>
      <p data-testid="ttl-countdown">
        {{
          remainingSec > 0
            ? `约 ${remainingSec} 秒后自动销毁 · 发送端现在可直接关闭`
            : "暂存已超时销毁"
        }}
      </p>
      <button type="button" class="secondary" @click="goHome">完成</button>
    </div>

    <div v-else class="panel">
      <div class="actions">
        <button
          type="button"
          class="secondary"
          data-testid="pick-files-btn"
          :disabled="busy"
          @click="handlePickFiles"
        >
          {{ pickedFiles.length ? "重新选择文件" : "选择文件" }}
        </button>
      </div>

      <ul v-if="pickedFiles.length" class="file-list">
        <li v-for="f in pickedFiles" :key="f.path">
          <strong>{{ f.name }}</strong>
          <small>{{ formatBytes(f.size) }}</small>
        </li>
      </ul>

      <template v-if="busy">
        <progress :value="sendPercent" max="100"></progress>
        <p>正在端到端加密并暂存 {{ sendPercent }}%</p>
      </template>
      <button
        v-else
        type="button"
        data-testid="confirm-send-btn"
        :disabled="pickedFiles.length === 0"
        @click="handleSendFiles"
      >
        加密发送{{
          pickedFiles.length ? ` (${formatBytes(totalPickedBytes)})` : ""
        }}
      </button>
    </div>

    <p v-if="message" role="status">{{ message }}</p>
  </section>

  <section v-else class="subpage">
    <button type="button" class="link-btn back" @click="goHome">← 返回</button>
    <h1>接收文件</h1>

    <div v-if="savedFiles.length" class="panel" data-testid="saved-files-panel">
      <h2>已解密保存（宿主机密文已销毁）</h2>
      <ul class="file-list">
        <li v-for="f in savedFiles" :key="f.path">
          <strong>{{ f.name }}</strong>
          <small>{{ formatBytes(f.size) }} · {{ f.path }}</small>
        </li>
      </ul>
      <button type="button" class="secondary" @click="goHome">返回</button>
    </div>

    <form v-else class="panel" @submit.prevent="handleReceiveByCode">
      <label>
        六位取件码
        <input
          data-testid="code-input"
          type="text"
          inputmode="numeric"
          pattern="[0-9]{6}"
          maxlength="6"
          autocomplete="off"
          placeholder="输入 6 位取件码"
          :value="codeInput"
          :disabled="busy"
          @input="normalizeCode"
        />
      </label>

      <p v-if="busy">
        正在拉取密文并本地解密{{
          recvBytes > 0 ? ` (${formatBytes(recvBytes)})` : "…"
        }}
      </p>

      <div class="actions">
        <button
          type="submit"
          data-testid="confirm-receive-btn"
          :disabled="busy || codeInput.length !== 6"
        >
          提取并解密
        </button>
        <button
          type="button"
          class="secondary"
          data-testid="scan-qr-btn"
          :disabled="busy"
          @click="handleScanQr"
        >
          扫码提取
        </button>
      </div>
    </form>

    <p v-if="message" role="status">{{ message }}</p>
  </section>

  <footer v-if="status.role === 'host'" class="host-bar">
    <span>宿主机 · {{ status.hostAddr }}</span>
    <div class="host-actions">
      <button type="button" class="link-btn" @click="toggleHostQr">
        {{ showHostQr ? "隐藏连接码" : "连接码" }}
      </button>
      <button
        type="button"
        class="link-btn danger"
        data-testid="stop-host-btn"
        :disabled="busy"
        @click="handleStopHost"
      >
        停止服务
      </button>
    </div>
    <div v-if="showHostQr && hostQrSvg" class="host-qr-pop">
      <div class="qr-box" v-html="hostQrSvg"></div>
      <small>{{ status.joinUri }}</small>
    </div>
  </footer>
</template>
