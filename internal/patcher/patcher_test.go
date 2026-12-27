package patcher

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEmbeddedBag(t *testing.T) {
	bag, err := LoadEmbeddedBag()
	if err != nil {
		t.Fatalf("LoadEmbeddedBag failed: %v", err)
	}
	for _, key := range []string{"Weixin", "Wechat", "QQNT", "QQ", "TIM"} {
		if bag.Apps[key] == nil {
			t.Errorf("expected app %q in embedded bag", key)
		}
	}
	if bag.PatchVersion <= 0 {
		t.Errorf("expected positive PatchVersion, got %d", bag.PatchVersion)
	}
	wx := bag.Apps["Weixin"]
	cm := wx.FileCommonModifyInfos["Weixin.dll"]
	if len(cm) == 0 || len(cm[0].ReplacePatterns) == 0 {
		t.Fatalf("expected Weixin.dll common modify patterns")
	}
	if cat := cm[0].ReplacePatterns[0].Category; cat != "防撤回" {
		t.Errorf("unexpected UTF-8 category: got %q, want %q", cat, "防撤回")
	}
}

func TestByteArrayJSONRoundTrip(t *testing.T) {
	orig := ByteArray{0x00, 0x3F, 0x90, 0xFF}
	data, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(data) != "[0,63,144,255]" {
		t.Fatalf("got %s, want [0,63,144,255]", string(data))
	}
	var got ByteArray
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !bytes.Equal(orig, got) {
		t.Fatalf("roundtrip mismatch: got %v, want %v", got, orig)
	}
}

func TestVersionCompareAndRange(t *testing.T) {
	cases := []struct {
		v1, v2 string
		want   int
	}{
		{"4.1.12.0", "4.1.12.0", 0},
		{"4.1.12.1", "4.1.12.0", 1},
		{"4.1.9.0", "4.1.12.0", -1},
		{"", "4.1.12.0", 1},
		{"4.1.12.0", "", -1},
		{"9.9.37-54395", "9.9.36-53644", 1},
	}
	for _, tc := range cases {
		if got := CompareVersion(tc.v1, tc.v2); got != tc.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", tc.v1, tc.v2, got, tc.want)
		}
	}
	if !IsInVersionRange("4.1.12.5", "4.1.12.0", "") {
		t.Errorf("expected 4.1.12.5 in (4.1.12.0, inf)")
	}
	if IsInVersionRange("4.1.12.0", "4.1.12.0", "") {
		t.Errorf("start bound should be exclusive")
	}
}

func TestFuzzyMatcherWildcard(t *testing.T) {
	hay := []byte{0x01, 0x02, 0xAA, 0xBB, 0x11, 0x22, 0xCC, 0xDD, 0x03, 0xAA, 0xBB, 0x99, 0x88, 0xCC, 0xDD}
	pat := []byte{0xAA, 0xBB, Wildcard, Wildcard, 0xCC, 0xDD}
	hits, err := MatchAll(hay, pat)
	if err != nil {
		t.Fatalf("MatchAll: %v", err)
	}
	if len(hits) != 2 || hits[0] != 2 || hits[1] != 9 {
		t.Fatalf("got hits %v, want [2 9]", hits)
	}
}

func TestApplyPatchAndRestoreSynthetic(t *testing.T) {
	dir := t.TempDir()
	dllPath := filepath.Join(dir, "Weixin.dll")
	orig := []byte{
		0x90, 0x90, 0x48, 0x89, 0x86, 0x12, 0x34, 0x56, 0x78, 0x4C, 0x89, 0xAD, 0x08, 0x02, 0x00, 0x00, 0x4C, 0x8D, 0x05, 0xCC,
	}
	if err := os.WriteFile(dllPath, orig, 0o644); err != nil {
		t.Fatal(err)
	}

	bag := &Bag{
		Apps: map[string]*AppConfig{
			"Weixin": {
				Name: "Weixin",
				FileTargetInfos: map[string]*TargetInfo{
					"Weixin.dll": {Name: "Weixin.dll", RelativePath: "Weixin.dll"},
				},
				FileCommonModifyInfos: map[string][]CommonModifyInfo{
					"Weixin.dll": {
						{
							Name:         "Weixin.dll",
							StartVersion: "",
							EndVersion:   "",
							ReplacePatterns: []ReplacePattern{
								{
									Category: "防撤回",
									Search:   ByteArray{0x48, 0x89, 0x86, Wildcard, Wildcard, Wildcard, Wildcard, 0x4C, 0x89, 0xAD},
									Replace:  ByteArray{0x48, 0x29, 0x86, Wildcard, Wildcard, Wildcard, Wildcard, 0x4C, 0x89, 0xAD},
								},
							},
						},
					},
				},
			},
		},
	}

	msg, err := ApplyPatch("Weixin", dir, []string{"防撤回"}, bag)
	if err != nil {
		t.Fatalf("ApplyPatch failed: %v", err)
	}
	if msg == "" {
		t.Fatalf("expected non-empty patch message")
	}

	patched, err := os.ReadFile(dllPath)
	if err != nil {
		t.Fatal(err)
	}
	// Byte at index 3 changed from 0x89 to 0x29; wildcard bytes preserved.
	if patched[3] != 0x29 || patched[5] != 0x12 || patched[6] != 0x34 {
		t.Fatalf("unexpected patched bytes: %x", patched)
	}

	// Re-applying should detect already installed.
	if _, err := ApplyPatch("Weixin", dir, []string{"防撤回"}, bag); !errors.Is(err, ErrAlreadyInstalled) {
		t.Fatalf("expected ErrAlreadyInstalled, got %v", err)
	}

	// Installed features detection should report 防撤回.
	installed := FindReplacedFunctions(patched, bag.Apps["Weixin"].FileCommonModifyInfos["Weixin.dll"][0].ReplacePatterns)
	if len(installed) != 1 || installed[0] != "防撤回" {
		t.Fatalf("expected [防撤回], got %v", installed)
	}

	// Restore should bring original bytes back.
	if err := RestoreBackup("Weixin", dir, bag); err != nil {
		t.Fatalf("RestoreBackup failed: %v", err)
	}
	restored, err := os.ReadFile(dllPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, orig) {
		t.Fatalf("restored mismatch: got %x, want %x", restored, orig)
	}
}
