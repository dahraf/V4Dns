package system

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNetworkManagerRunningOutput(t *testing.T) {
	if !networkManagerRunning("running\n") {
		t.Fatal("expected nmcli running status to be detected")
	}
	for _, output := range []string{"not running", "unknown", ""} {
		if networkManagerRunning(output) {
			t.Errorf("unexpected running status for %q", output)
		}
	}
}

func TestChooseResolverManager(t *testing.T) {
	tests := []struct { name string; resolved, nm, resolvconf, symlink bool; target string; want ResolverManager }{
		{"NetworkManager takes precedence", true, true, true, true, "/run/systemd/resolve/stub-resolv.conf", ResolverNetworkManager},
		{"systemd resolved symlink", true, false, false, true, "/run/systemd/resolve/stub-resolv.conf", ResolverSystemdResolved},
		{"resolvconf", false, false, true, false, "", ResolverResolvconf},
		{"static file", false, false, false, false, "", ResolverStatic},
		{"unknown symlink", false, false, false, true, "../run/custom/resolv.conf", ResolverUnknown},
	}
	for _, tt := range tests { t.Run(tt.name, func(t *testing.T) {
		if got := chooseResolverManager(tt.resolved, tt.nm, tt.resolvconf, tt.symlink, tt.target); got != tt.want { t.Fatalf("got %q, want %q", got, tt.want) }
	}) }
}

func TestDetectReadsOSAndResolvConf(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=ubuntu\nPRETTY_NAME=\"Ubuntu 26.04\"\nVERSION_ID=\"26.04\"\n"), 0644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "etc/resolv.conf"), []byte("# generated\nnameserver 127.0.0.53\nsearch example.test\n"), 0644); err != nil { t.Fatal(err) }
	got, err := Detect(root)
	if err != nil { t.Fatal(err) }
	if got.OSID != "ubuntu" || got.OSName != "Ubuntu 26.04" { t.Fatalf("unexpected OS metadata: %+v", got) }
	if len(got.ResolvConfServers) != 1 || got.ResolvConfServers[0] != "127.0.0.53" { t.Fatalf("unexpected resolvers: %#v", got.ResolvConfServers) }
	if got.ResolverManager != ResolverStatic { t.Fatalf("got manager %q", got.ResolverManager) }
}
