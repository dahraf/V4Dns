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
	tests := []struct {
		name                  string
		resolved, nm, regular bool
		target                string
		marker, want          ResolverManager
	}{
		{"NetworkManager with resolved backend", true, true, false, "/run/systemd/resolve/stub-resolv.conf", "", ResolverNetworkManager},
		{"systemd resolved symlink", true, false, false, "../run/systemd/resolve/stub-resolv.conf", "", ResolverSystemdResolved},
		{"inactive resolved is not writable", false, false, false, "../run/systemd/resolve/stub-resolv.conf", "", ResolverUnknown},
		{"NetworkManager runtime symlink", false, true, false, "/var/run/NetworkManager/resolv.conf", "", ResolverNetworkManager},
		{"NetworkManager generated regular file", false, true, true, "", ResolverNetworkManager, ResolverNetworkManager},
		{"NetworkManager does not own every regular file", false, true, true, "", "", ResolverUnknown},
		{"resolvconf symlink even with NetworkManager running", false, true, false, "/run/resolvconf/resolv.conf", "", ResolverResolvconf},
		{"openresolv generated regular file", false, false, true, "", ResolverResolvconf, ResolverResolvconf},
		{"static file", false, false, true, "", "", ResolverStatic},
		{"unknown symlink", true, false, false, "../run/custom/systemd/resolve/resolv.conf", "", ResolverUnknown},
		{"missing file", false, false, false, "", "", ResolverUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := chooseResolverManager(tt.resolved, tt.nm, tt.regular, cleanResolvTarget(tt.target), tt.marker); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIPv6DefaultRouteExcludesKernelReject(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ipv6_route")
	const prefix = "00000000000000000000000000000000 00 00000000000000000000000000000000 00 "
	rejected := prefix + "00000000000000000000000000000000 ffffffff 00000001 00000000 00200200 lo\n"
	active := prefix + "fe800000000000000000000000000001 00000400 00000001 00000000 00000003 eth0\n"
	for _, tt := range []struct {
		content string
		want    bool
	}{
		{rejected, false}, {rejected + active, true},
	} {
		if err := os.WriteFile(p, []byte(tt.content), 0600); err != nil {
			t.Fatal(err)
		}
		if got := hasIPv6DefaultRoute(p); got != tt.want {
			t.Fatalf("got %v, want %v", got, tt.want)
		}
	}
}

func TestDetectReadsOSAndResolvConf(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/os-release"), []byte("ID=ubuntu\nPRETTY_NAME=\"Ubuntu 26.04\"\nVERSION_ID=\"26.04\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/resolv.conf"), []byte("# generated\nnameserver 127.0.0.53\nsearch example.test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.OSID != "ubuntu" || got.OSName != "Ubuntu 26.04" {
		t.Fatalf("unexpected OS metadata: %+v", got)
	}
	if len(got.ResolvConfServers) != 1 || got.ResolvConfServers[0] != "127.0.0.53" {
		t.Fatalf("unexpected resolvers: %#v", got.ResolvConfServers)
	}
	if got.ResolverManager != ResolverStatic {
		t.Fatalf("got manager %q", got.ResolverManager)
	}
}
