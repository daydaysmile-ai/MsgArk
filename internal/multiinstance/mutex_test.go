//go:build windows

package multiinstance

import (
	"testing"
	"unsafe"
)

func TestSystemHandleEntrySize64(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(systemHandleEntry{}); got != 24 {
			t.Fatalf("expected 64-bit SYSTEM_HANDLE_TABLE_ENTRY_INFO size 24, got %d", got)
		}
	}
}

func TestIsWeChatMutexName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{`\Sessions\1\BaseNamedObjects\_WeChat_App_Instance_Identity_Mutex_Name`, true},
		{`\Sessions\1\BaseNamedObjects\XWeChat_App_Instance_Identity_Mutex_Name`, true},
		{`\Sessions\1\BaseNamedObjects\SomeOtherMutex`, false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsWeChatMutexName(tc.name); got != tc.want {
			t.Errorf("IsWeChatMutexName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
