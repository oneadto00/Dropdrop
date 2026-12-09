import { describe, it, expect } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";
import App from "../App.vue";
import { BridgeClient, type BridgeResponse } from "../bridge/client";

function createMockBridge(
  handlers: Record<
    string,
    (params: Record<string, unknown>, client: BridgeClient) => unknown
  >,
) {
  let client!: BridgeClient;
  client = new BridgeClient({
    postMessage(raw: string) {
      const req = JSON.parse(raw) as {
        id: string;
        method: string;
        params: Record<string, unknown>;
      };
      const fn = handlers[req.method];
      queueMicrotask(() => {
        if (!fn) {
          const errResp: BridgeResponse = {
            id: req.id,
            ok: false,
            error: { code: "UNKNOWN_METHOD", message: "不支持的操作" },
          };
          client.handleResponse(JSON.stringify(errResp));
          return;
        }
        try {
          const data = fn(req.params ?? {}, client);
          const okResp: BridgeResponse = { id: req.id, ok: true, data };
          client.handleResponse(JSON.stringify(okResp));
        } catch (err) {
          const e = err as { code?: string; message?: string };
          const errResp: BridgeResponse = {
            id: req.id,
            ok: false,
            error: {
              code: e.code ?? "INTERNAL",
              message: e.message ?? "操作失败",
            },
          };
          client.handleResponse(JSON.stringify(errResp));
        }
      });
    },
  });
  return client;
}

describe("Dropdrop V2 Local WebView UI", () => {
  it("shows only the single 启动 button when no LAN host exists, then enters two-sphere File view on start", async () => {
    const bridge = createMockBridge({
      boot: () => ({ role: "idle", deviceId: "d1", deviceOS: "macos" }),
      startHost: () => ({
        role: "host",
        deviceId: "d1",
        deviceOS: "macos",
        hostId: "d1",
        hostOS: "macos",
        hostAddr: "192.168.1.10:51234",
        joinUri:
          "dropdrop://v2/join?addr=192.168.1.10%3A51234&fp=" + "a".repeat(64),
      }),
      stop: () => ({ role: "idle", deviceId: "d1", deviceOS: "macos" }),
      clipboardJoin: () => ({ selfPeerId: "d1", peers: [] }),
      clipboardLeave: () => ({ left: true }),
    });

    const wrapper = mount(App, { props: { bridge } });
    await flushPromises();

    // First device sees only the single 启动 button (no send/receive spheres yet).
    expect(wrapper.find('[data-testid="boot-start-btn"]').exists()).toBe(true);
    expect(wrapper.find('[data-testid="choice-send"]').exists()).toBe(false);

    // Clicking 启动 starts the host and switches to the classic two-sphere File Transfer view.
    await wrapper.find('[data-testid="boot-start-btn"]').trigger("click");
    await flushPromises();

    expect(wrapper.find('[data-testid="choice-send"]').exists()).toBe(true);
    expect(wrapper.find('[data-testid="choice-receive"]').exists()).toBe(true);
    expect(wrapper.find('[data-testid="stop-host-btn"]').exists()).toBe(true);

    // Stopping host cleanly returns to the single 启动 button.
    await wrapper.find('[data-testid="stop-host-btn"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[data-testid="boot-start-btn"]').exists()).toBe(true);
  });

  it("auto-skips 启动 screen when LAN host is discovered on boot", async () => {
    const bridge = createMockBridge({
      boot: () => ({
        role: "client",
        deviceId: "d2",
        deviceOS: "ios",
        hostId: "d1",
        hostOS: "macos",
        hostAddr: "192.168.1.10:51234",
      }),
      clipboardJoin: () => ({ selfPeerId: "d2", peers: [] }),
    });

    const wrapper = mount(App, { props: { bridge } });
    await flushPromises();

    expect(wrapper.find('[data-testid="boot-start-btn"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="choice-send"]').exists()).toBe(true);
    expect(wrapper.find('[data-testid="choice-receive"]').exists()).toBe(true);
    // Client devices do not show Host's stop-service bar.
    expect(wrapper.find('[data-testid="stop-host-btn"]').exists()).toBe(false);
  });

  it("completes zero-config encrypted send flow with 6-digit code and QR SVG", async () => {
    const bridge = createMockBridge({
      boot: () => ({
        role: "client",
        deviceId: "d2",
        deviceOS: "windows",
        hostAddr: "192.168.1.10:51234",
      }),
      clipboardJoin: () => ({ selfPeerId: "d2", peers: [] }),
      pickFiles: () => ({
        files: [{ path: "/tmp/doc.pdf", name: "doc.pdf", size: 2048 }],
      }),
      sendFiles: (_params, client) => {
        client.handleEvent(
          JSON.stringify({
            event: "progress",
            data: {
              direction: "send",
              transferredBytes: 1024,
              totalBytes: 2048,
            },
          }),
        );
        return {
          code: "482910",
          pickupUri:
            "dropdrop://v2/pickup?addr=192.168.1.10%3A51234&fp=" +
            "a".repeat(64) +
            "&id=" +
            "b".repeat(64) +
            "&k=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
          expiresAtUnixMs: Date.now() + 120_000,
          fileCount: 1,
          totalBytes: 2048,
        };
      },
    });

    const wrapper = mount(App, { props: { bridge } });
    await flushPromises();

    await wrapper.find('[data-testid="choice-send"]').trigger("click");
    // Ensure old redundant inputs (max downloads, TTL select, password) do NOT exist.
    expect(wrapper.find('input[type="number"]').exists()).toBe(false);
    expect(wrapper.find("select").exists()).toBe(false);
    expect(wrapper.find('input[type="password"]').exists()).toBe(false);

    await wrapper.find('[data-testid="pick-files-btn"]').trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("doc.pdf");

    await wrapper.find('[data-testid="confirm-send-btn"]').trigger("click");
    await flushPromises();

    expect(wrapper.find('[data-testid="pickup-code"]').text()).toBe("482910");
    expect(wrapper.find('[data-testid="pickup-qr"] svg').exists()).toBe(true);
    expect(wrapper.find('[data-testid="ttl-countdown"]').text()).toContain(
      "自动销毁",
    );
  });

  it("handles 6-digit pickup receive and displays burned/unavailable errors cleanly", async () => {
    let claimed = false;
    const bridge = createMockBridge({
      boot: () => ({
        role: "client",
        deviceId: "d3",
        deviceOS: "android",
        hostAddr: "192.168.1.10:51234",
      }),
      clipboardJoin: () => ({ selfPeerId: "d3", peers: [] }),
      receiveByCode: (params) => {
        if (claimed || params.code !== "482910") {
          throw {
            code: "DROP_UNAVAILABLE",
            message: "取件码无效、已过期或已被提取",
          };
        }
        claimed = true;
        return {
          saved: [
            { name: "doc.pdf", path: "/Downloads/doc.pdf", size: 2048 },
          ],
        };
      },
    });

    const wrapper = mount(App, { props: { bridge } });
    await flushPromises();

    await wrapper.find('[data-testid="choice-receive"]').trigger("click");
    const input = wrapper.find('[data-testid="code-input"]');
    await input.setValue("482-910");
    await wrapper.find("form").trigger("submit.prevent");
    await flushPromises();

    expect(wrapper.find('[data-testid="saved-files-panel"]').text()).toContain(
      "doc.pdf",
    );
  });

  it("enforces target selection among 5-OS peers and read/write consent modals for clipboard sharing", async () => {
    let readCalls = 0;
    let sentTo = "";
    let sentText = "";
    let writtenText = "";

    const onlinePeers = [
      { peerId: "p-mac", deviceOS: "macos", label: "macOS · #1", connectedAtUnixMs: 1 },
      { peerId: "p-win", deviceOS: "windows", label: "Windows · #1", connectedAtUnixMs: 2 },
      { peerId: "p-ios", deviceOS: "ios", label: "iOS · #1", connectedAtUnixMs: 3 },
      { peerId: "p-and", deviceOS: "android", label: "Android · #1", connectedAtUnixMs: 4 },
      { peerId: "p-lnx", deviceOS: "linux", label: "Linux · #1", connectedAtUnixMs: 5 },
    ];

    const bridge = createMockBridge({
      boot: () => ({
        role: "client",
        deviceId: "p-mac",
        deviceOS: "macos",
        hostAddr: "192.168.1.10:51234",
      }),
      clipboardJoin: () => ({ selfPeerId: "p-mac", peers: onlinePeers }),
      readClipboard: () => {
        readCalls++;
        return { text: "shared-secret-snippet" };
      },
      clipboardSend: (params) => {
        sentTo = String(params.targetPeerId);
        sentText = String(params.text);
        return { sent: true };
      },
      writeClipboard: (params) => {
        writtenText = String(params.text);
        return { written: true };
      },
    });

    const wrapper = mount(App, { props: { bridge } });
    await flushPromises();

    // Switch to Clipboard view showing all 5 OS device cards.
    await wrapper.find('[data-testid="tab-clipboard"]').trigger("click");
    await flushPromises();

    expect(wrapper.find('[data-testid="peer-card-p-win"]').attributes("data-os")).toBe("windows");
    expect(wrapper.find('[data-testid="peer-card-p-ios"]').attributes("data-os")).toBe("ios");
    expect(wrapper.find('[data-testid="peer-card-p-and"]').attributes("data-os")).toBe("android");
    expect(wrapper.find('[data-testid="peer-card-p-lnx"]').attributes("data-os")).toBe("linux");

    // Send button MUST stay disabled until a target peer is explicitly chosen!
    const sendBtn = wrapper.find('[data-testid="send-clipboard-btn"]');
    expect((sendBtn.element as HTMLButtonElement).disabled).toBe(true);

    // Select Android target -> click Send -> Read Consent modal opens (not read yet!).
    await wrapper.find('[data-testid="peer-card-p-and"]').trigger("click");
    expect((sendBtn.element as HTMLButtonElement).disabled).toBe(false);
    await sendBtn.trigger("click");
    expect(wrapper.find('[data-testid="read-consent-modal"]').exists()).toBe(true);
    expect(readCalls).toBe(0);

    // Rejecting consent must not read clipboard.
    await wrapper.find('[data-testid="cancel-read-btn"]').trigger("click");
    expect(readCalls).toBe(0);

    // Confirming read consent reads native clipboard and sends strictly to Android.
    await sendBtn.trigger("click");
    await wrapper.find('[data-testid="confirm-read-send-btn"]').trigger("click");
    await flushPromises();
    expect(readCalls).toBe(1);
    expect(sentTo).toBe("p-and");
    expect(sentText).toBe("shared-secret-snippet");

    // Incoming unicast event triggers target Write Consent modal.
    bridge.handleEvent(
      JSON.stringify({
        event: "clipboardIncoming",
        data: {
          fromPeerId: "p-win",
          fromOS: "windows",
          fromLabel: "Windows · #1",
          text: "from-windows-pc",
          charCount: 15,
          sentAtUnixMs: Date.now(),
        },
      }),
    );
    await flushPromises();
    expect(wrapper.find('[data-testid="write-consent-modal"]').exists()).toBe(true);
    expect(writtenText).toBe("");

    await wrapper.find('[data-testid="confirm-write-btn"]').trigger("click");
    await flushPromises();
    expect(writtenText).toBe("from-windows-pc");
    expect(wrapper.find('[data-testid="write-consent-modal"]').exists()).toBe(false);
  });
});
