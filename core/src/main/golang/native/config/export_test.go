package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/metacubex/mihomo/config"
)

func TestEffectiveYamlRoundTrip(t *testing.T) {
	const profile = `
mode: global
log-level: warning
find-process-mode: off
proxies: [{name: Local, type: direct}]
proxy-providers: {file: {type: file, path: local.yaml}}
proxy-groups:
  - {name: Outer, type: select, proxies: [Inner]}
  - {name: Inner, type: select, proxies: [Local]}
rules: ['MATCH,Outer']
dns:
  enable: true
  enhanced-mode: redir-host
  nameserver: [1.1.1.1]
  nameserver-policy: {z.example: 1.1.1.1, a.example: 9.9.9.9}
tun: {stack: mixed, enable: true}
tunnels: ['tcp,127.0.0.1:30100,127.0.0.1:30200,Local']
`
	dir := isolatedProfile(t, []byte(profile))
	output := filepath.Join(t.TempDir(), "effective.yaml")
	WriteOverride(OverrideSlotSession, `{"mixed-port":7890}`)
	ext := Extensions{ProfileMerge: `mixed-port: 1234`, GlobalScript: `function main(c) { c.secret = String(Math.random()); return c }`}
	_, parsed, err := prepareConfig(dir, ext, output)
	if err != nil {
		t.Fatal(err)
	}
	defer destroyProviders(parsed)
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := config.UnmarshalRawConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if raw.Secret == "" || raw.Secret != parsed.Controller.Secret {
		t.Fatal("snapshot and parsed runtime configuration have different script results")
	}
	if raw.MixedPort != 7890 || raw.Tun.Enable || raw.ProxyProvider["file"]["path"] != dir+"/providers/local.yaml" {
		t.Fatal("snapshot lost app ownership or provider normalization")
	}
	if raw.ProxyGroup[0]["name"] != "Outer" || raw.DNS.NameServerPolicy.Oldest().Key != "z.example" {
		t.Fatal("snapshot changed the original proxy group or DNS policy order")
	}
	if raw.Mode.String() != "global" || raw.LogLevel.String() != "warning" || raw.Tun.Stack.String() != "Mixed" ||
		raw.DNS.EnhancedMode.String() != "redir-host" || !reflect.DeepEqual(raw.Tunnels[0].Network, []string{"tcp"}) {
		t.Fatal("snapshot lost typed configuration values")
	}
	if err := validateRaw(raw); err != nil {
		t.Fatalf("exported YAML failed mihomo validation: %v", err)
	}
	if info, err := os.Stat(output); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("snapshot mode = %v", info.Mode())
	}
}

func TestEffectiveYamlPublication(t *testing.T) {
	dir := isolatedProfile(t, []byte("dns: {enable: true, enhanced-mode: redir-host, nameserver: [1.1.1.1]}\nproxies: [{name: Local, type: direct}]\n"))
	target := t.TempDir()
	output := filepath.Join(target, "applied.yaml")
	if err := WriteEffectiveYaml(dir, Extensions{}, output); err != nil {
		t.Fatal(err)
	}
	previous, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	bad := Extensions{GlobalMerge: `rules: ["UNKNOWN,invalid"]`}
	if err := Load(dir, bad, output); err == nil {
		t.Fatal("invalid runtime load succeeded")
	}
	if err := WriteEffectiveYaml(dir, bad, output); err == nil {
		t.Fatal("invalid export succeeded")
	}
	if err := Validate(dir, Extensions{GlobalMerge: `mixed-port: 4567`}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(output)
	if err != nil || !bytes.Equal(got, previous) {
		t.Fatal("failed load/export or validation changed the snapshot")
	}
	if err := WriteEffectiveYaml(dir, Extensions{}, target); err == nil {
		t.Fatal("publishing over a directory succeeded")
	}
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if matched, _ := filepath.Match(".effective-*.yaml", entry.Name()); matched {
			t.Fatal("failed publication left a temporary snapshot")
		}
	}
}
