package bridge_suite

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oneadto00/dropdrop/core/bridge"
	"github.com/oneadto00/dropdrop/core/engine"
)

func shaFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing synced UI asset %s: %v", p, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// TestSuiteThreeShellUIAssetsIdentical verifies that Desktop, Android, and Apple shells
// carry byte-for-byte identical local WebView bundles (preventing cross-platform UI drift).
func TestSuiteThreeShellUIAssetsIdentical(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	shells := []string{
		filepath.Join(repoRoot, "apps", "desktop", "assets", "web"),
		filepath.Join(repoRoot, "apps", "android", "app", "src", "main", "assets", "web"),
		filepath.Join(repoRoot, "apps", "apple", "Sources", "DropdropAppleShell", "Resources", "web"),
	}
	files := []string{"index.html", filepath.Join("assets", "dropdrop.js"), filepath.Join("assets", "dropdrop.css")}

	for _, rel := range files {
		ref := shaFile(t, filepath.Join(shells[0], rel))
		for _, dir := range shells[1:] {
			got := shaFile(t, filepath.Join(dir, rel))
			if got != ref {
				t.Fatalf("UI bundle drift detected for %s in %s (run `npm --prefix ui run build && node scripts/sync-ui.mjs`)", rel, dir)
			}
		}
	}
}

// TestSuiteBridgeErrorCodeContract validates standardized error responses expected by ui/src/bridge/client.ts.
func TestSuiteBridgeErrorCodeContract(t *testing.T) {
	eng, err := engine.New(engine.Config{
		DeviceOS:      engine.OSLinux,
		SpoolDir:      t.TempDir(),
		AllowLoopback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Stop() }()

	router := bridge.NewRouter(eng)

	cases := []struct {
		name     string
		req      string
		wantCode string
	}{
		{"malformed_json", "{bad", "BAD_REQUEST"},
		{"unknown_method", `{"id":"1","method":"nonexistent"}`, "UNKNOWN_METHOD"},
		{"send_when_idle", `{"id":"2","method":"sendFiles","params":{"paths":["/tmp/x"]}}`, "NOT_CONNECTED"},
		{"recv_when_idle", `{"id":"3","method":"receiveByCode","params":{"code":"123456","destDir":"/tmp"}}`, "NOT_CONNECTED"},
		{"invalid_join_uri", `{"id":"4","method":"connectJoinUri","params":{"uri":"http://invalid"}}`, "INVALID_QR"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := router.DispatchJSON(context.Background(), tc.req, nil)
			var resp struct {
				OK    bool `json:"ok"`
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(raw), &resp); err != nil {
				t.Fatalf("invalid response JSON: %s", raw)
			}
			if resp.OK || resp.Error.Code != tc.wantCode || resp.Error.Message == "" {
				t.Fatalf("got %+v, want error.code=%q with non-empty message", resp, tc.wantCode)
			}
		})
	}
}
