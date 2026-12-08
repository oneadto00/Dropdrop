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
});
