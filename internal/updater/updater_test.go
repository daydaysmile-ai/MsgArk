package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.0", "v1.1.9", 1},
		{"1.0.0", "v1.0.0", 0},
		{"v1.0.0", "v1.0.1", -1},
		{"v2.0", "v1.9.9", 1},
		{"v1.2.3-beta", "v1.2.3", 0},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseSHA256Sums(t *testing.T) {
	const want = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	txt := want + " *MsgArk.exe\n" +
		"0000000000000000000000000000000000000000000000000000000000000000  other.zip\n"
	if got := ParseSHA256Sums(txt, "MsgArk.exe"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := ParseSHA256Sums(txt, "missing.exe"); got != "" {
		t.Fatalf("expected empty for missing file, got %q", got)
	}
}

func TestCheckLatestAndDownloadVerify(t *testing.T) {
	payload := []byte("fake-msgark-binary-bytes-for-test")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/example/MsgArk/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.2.0",
				"name":     "MsgArk v1.2.0",
				"body":     "New features",
				"html_url": srv.URL + "/releases/v1.2.0",
				"assets": []map[string]any{
					{"name": "MsgArk.exe", "browser_download_url": srv.URL + "/dl/MsgArk.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/MsgArk.exe":
			_, _ = w.Write(payload)
		case "/dl/SHA256SUMS.txt":
			_, _ = w.Write([]byte(hexSum + "  MsgArk.exe\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oldBase := APIBaseURL
	APIBaseURL = srv.URL
	defer func() { APIBaseURL = oldBase }()

	rel, hasUpdate, err := CheckLatest(context.Background(), "example/MsgArk", "v1.0.0")
	if err != nil {
		t.Fatalf("CheckLatest failed: %v", err)
	}
	if !hasUpdate || rel.TagName != "v1.2.0" || rel.AssetName != "MsgArk.exe" {
		t.Fatalf("unexpected release result: hasUpdate=%v rel=%+v", hasUpdate, rel)
	}

	dst := filepath.Join(t.TempDir(), "MsgArk.exe.new")
	if err := DownloadAndVerify(context.Background(), rel, dst, nil); err != nil {
		t.Fatalf("DownloadAndVerify failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded content mismatch: err=%v len=%d", err, len(got))
	}
}
