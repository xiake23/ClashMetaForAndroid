package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/metacubex/mihomo/component/age"
	C "github.com/metacubex/mihomo/constant"
)

func TestAdditiveMerge(t *testing.T) {
	doc, err := parseMerge(`
hosts: {OLD: 1}
dns: {nameserver: [base], nameserver-policy: {old: base}, fallback-filter: {domain: [old]}}
rules: ['DOMAIN,base.test,DIRECT', 'DOMAIN,base.test,DIRECT', 'MATCH,DIRECT']
proxies: [{name: A, type: direct}, {name: B, port: 80, udp: true}]
proxy-groups: [{name: Select, type: select, proxies: [A, B]}]
proxy-providers: {Example: {type: http, health-check: {enable: true, interval: 1}}}
`)
	if err != nil {
		t.Fatal(err)
	}
	patch, err := parseMerge(`
HOSTS: {NEW: 2}
DNS: {nameserver-policy: {New: merged}, fallback-filter: {geoip: false}}
Rules: ['DOMAIN,new.test,DIRECT', 'MATCH,Select']
proxies: [{name: B, port: 81}, {name: C, type: direct}]
proxy-groups: [{name: Select, proxies: [B, C]}]
proxy-providers: {Example: {health-check: {interval: 2}}}
`)
	if err != nil {
		t.Fatal(err)
	}
	mergeExtension(doc, patch)
	want, err := parseMerge(`
hosts: {OLD: 1, NEW: 2}
dns: {nameserver: [base], nameserver-policy: {old: base, New: merged}, fallback-filter: {domain: [old], geoip: false}}
rules: ['DOMAIN,new.test,DIRECT', 'DOMAIN,base.test,DIRECT', 'DOMAIN,base.test,DIRECT', 'MATCH,Select']
proxies: [{name: A, type: direct}, {name: B, port: 81, udp: true}, {name: C, type: direct}]
proxy-groups: [{name: Select, type: select, proxies: [A, B, C]}]
proxy-providers: {Example: {type: http, health-check: {enable: true, interval: 2}}}
`)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc, want) {
		t.Fatalf("merged = %#v, want %#v", doc, want)
	}
	mergeExtension(doc, patch)
	if !reflect.DeepEqual(doc, want) {
		t.Fatal("reapplying the same extension duplicated entries")
	}
}

func isolatedProfile(t *testing.T, data []byte) string {
	t.Helper()
	dir := t.TempDir()
	oldDir, oldSession := C.Path.HomeDir(), ReadOverride(OverrideSlotSession)
	C.SetHomeDir(dir)
	ClearOverride(OverrideSlotSession)
	t.Cleanup(func() { C.SetHomeDir(oldDir); WriteOverride(OverrideSlotSession, oldSession) })
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPipelineStagesAndOwnership(t *testing.T) {
	data := []byte(`
external-controller: profile
proxy-providers: {sample: {path: base.yaml}}
listeners: [{type: tun}, {type: socks}]
custom-field: marked
`)
	dir := isolatedProfile(t, data)
	WriteOverride(OverrideSlotPersist, `{"port":7000,"allow-lan":false,"dns":{"listen":"localhost:53","enable":true},"external-controller":"localhost:9090"}`)
	WriteOverride(OverrideSlotSession, `{"port":7001}`)
	ext := Extensions{Name: "测试 Profile", GlobalMerge: `mixed-port: 1`, GlobalScript: `function main(c, name) {
 if (name !== '测试 Profile' || c.port !== 7001 || c['mixed-port'] !== 1 || c['external-controller'] !== 'localhost:9090' || c['custom-field'] !== 'marked' || c.tun.enable || c.listeners.length !== 1 || c['proxy-providers'].sample.path !== 'base.yaml') throw Error('unexpected input');
 c['mixed-port']++; return c;
 }`, ProfileMerge: `socks-port: 3`, ProfileScript: `function main(c) {
 c['mixed-port'] += c['socks-port']; c.port = 'invalid'; c['allow-lan'] = true;
 c.dns.listen = 'changed'; c.dns.ipv6 = true; c['external-controller'] = ''; c['external-ui'] = '';
 c.tun = {enable: true, 'auto-route': true, 'auto-detect-interface': true, mtu: 1400}; c.profile = {};
 c.listeners.push({type:'redir'}); c['proxy-providers'].sample.path = 'sub/../changed.yaml'; return c;
 }`}
	raw, err := UnmarshalAndPatch(dir, ext)
	if err != nil {
		t.Fatal(err)
	}
	if raw.Port != 7001 || raw.AllowLan || raw.MixedPort != 5 || !raw.DNS.IPv6 || raw.DNS.Listen != "localhost:53" || raw.ExternalController != "localhost:9090" || raw.ExternalUI != dir+"/ui" {
		t.Fatalf("incorrect override or stage order: port=%d mixed=%d allow-lan=%v dns=%+v controller=%s ui=%s", raw.Port, raw.MixedPort, raw.AllowLan, raw.DNS, raw.ExternalController, raw.ExternalUI)
	}
	if raw.Tun.Enable || raw.Tun.AutoRoute || raw.Tun.AutoDetectInterface || raw.Tun.MTU != 1400 || !raw.Profile.StoreFakeIP || raw.Profile.StoreSelected || len(raw.Listeners) != 1 {
		t.Fatalf("incorrect platform constraints: tun=%+v profile=%+v listeners=%v", raw.Tun, raw.Profile, raw.Listeners)
	}
	if got := raw.ProxyProvider["sample"]["path"]; got != dir+"/providers/changed.yaml" {
		t.Fatalf("provider path = %v", got)
	}
}

func TestPipelineNormalizesFinalProvidersOnce(t *testing.T) {
	dir := isolatedProfile(t, []byte("proxy-providers: {base: {path: original.yaml}}\n"))
	raw, err := UnmarshalAndPatch(dir, Extensions{ProfileMerge: `
rule-providers: {custom: {path: sub/../changed.yaml}}
proxy-providers: {inline: {type: inline}}
`})
	if err != nil {
		t.Fatal(err)
	}
	if raw.ProxyProvider["base"]["path"] != dir+"/providers/original.yaml" || raw.RuleProvider["custom"]["path"] != dir+"/providers/changed.yaml" || raw.ProxyProvider["inline"]["path"] != nil {
		t.Fatalf("incorrect final paths: proxies=%v rules=%v", raw.ProxyProvider, raw.RuleProvider)
	}
}

func TestPipelineEncryptedProfileAndDNS(t *testing.T) {
	secret, public, err := age.GenX25519KeyPair()
	if err != nil {
		t.Fatal(err)
	}
	data, err := age.EncryptBytes([]byte("proxies: [{name: Test, type: direct}]\n"), public)
	if err != nil {
		t.Fatal(err)
	}
	dir := isolatedProfile(t, data)
	age.SetGlobalSecretKeys(secret)
	t.Cleanup(func() { age.SetGlobalSecretKeys() })
	for _, ext := range []Extensions{{}, {ProfileMerge: `mixed-port: 8080`}} {
		raw, err := UnmarshalAndPatch(dir, ext)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw.Proxy) != 1 || !raw.DNS.Enable || strings.Count(strings.Join(raw.DNS.NameServer, ","), "system://") != 1 {
			t.Fatalf("incorrect decrypted profile/DNS: %+v", raw.DNS)
		}
	}
}

func TestStandaloneAndPipelineValidation(t *testing.T) {
	for _, source := range []string{"[one]", "null", "dns: [", "dns: {}\n---\nrules: []", "DNS: {}\ndns: {}"} {
		if err := ValidateExtensionSource(source, false); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	for _, script := range []bool{false, true} {
		if err := ValidateExtensionSource("  \n", script); err != nil {
			t.Fatal(err)
		}
	}
	if err := ValidateExtensionSource("function (", true); err == nil {
		t.Fatal("accepted invalid JavaScript")
	}
	dir := isolatedProfile(t, []byte("proxies: [{type: direct, name: Test}]"))
	if _, err := UnmarshalAndPatch(dir, Extensions{ProfileMerge: "rules: ["}); err == nil || !strings.Contains(err.Error(), "profile YAML") {
		t.Fatalf("unexpected merge error: %v", err)
	}
	if _, err := UnmarshalAndPatch(dir, Extensions{GlobalScript: "function main() {throw Error('oops')}"}); err == nil || !strings.Contains(err.Error(), "global JavaScript") {
		t.Fatalf("unexpected JS error: %v", err)
	}
	if _, err := UnmarshalAndPatch(dir, Extensions{GlobalMerge: "proxies: null"}); err == nil || !strings.Contains(err.Error(), "proxies") {
		t.Fatalf("missing final validation: %v", err)
	}
}

func TestDNSFallbackPreservesOwnedFields(t *testing.T) {
	for _, setting := range []string{`{"listen":"localhost:5353","nameserver":["8.8.8.8"]}`, `{"enable":false,"listen":"localhost:5353","nameserver":["8.8.8.8"]}`} {
		t.Run(setting, func(t *testing.T) {
			settings := []string{`{"dns":` + setting + `,"clash-for-android":{"append-system-dns":false}}`}
			for _, ext := range []Extensions{{}, {ProfileScript: `function main(c) {
    if (c.dns.enable !== true || c.dns.listen !== 'localhost:5353' || c.dns.nameserver.join() !== '8.8.8.8' || c['clash-for-android']['append-system-dns'] !== false) throw Error('wrong app values before extensions');
    c.dns = {enable:false, listen:'changed', nameserver:['other']}; c['clash-for-android']['append-system-dns']=true; return c;
   }`}} {
				raw, err := enhanceConfig([]byte("dns: {enable: false}\n"), t.TempDir(), ext, settings)
				if err != nil {
					t.Fatal(err)
				}
				if !raw.DNS.Enable || raw.DNS.Listen != "localhost:5353" || !reflect.DeepEqual(raw.DNS.NameServer, []string{"8.8.8.8"}) || raw.ClashForAndroid.AppendSystemDNS {
					t.Fatalf("wrong final fallback: dns=%+v app=%+v", raw.DNS, raw.ClashForAndroid)
				}
			}
		})
	}
}

func TestDNSPolicyOrderAcrossScripts(t *testing.T) {
	data := []byte(`dns:
  enable: true
  nameserver-policy: {z.example: base, a.example: base}
  proxy-server-nameserver-policy: {q.example: base, b.example: base}
`)
	ext := Extensions{GlobalMerge: `DNS: {nameserver-policy: {y.example: yaml, c.example: yaml}}`, GlobalScript: `function main(c) {
  const dns = c.dns;
  if (Object.keys(dns['nameserver-policy']).join() !== 'z.example,a.example,y.example,c.example' || Object.keys(dns['proxy-server-nameserver-policy']).join() !== 'q.example,b.example') throw Error('input order');
  dns['nameserver-policy'] = {'v.example':'js','d.example':'js'}; return c;
 }`, ProfileMerge: `dns: {listen: localhost:53}`, ProfileScript: `function main(c) {
  if(Object.keys(c.dns['nameserver-policy']).join() !== 'v.example,d.example') throw Error('lost global JS order');
  c.dns['proxy-server-nameserver-policy']={'x.example':'js','e.example':'js'}; return c;
 }`}
	raw, err := enhanceConfig(data, t.TempDir(), ext, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		policy      *policyMap
		first, last string
	}{{raw.DNS.NameServerPolicy, "v.example", "d.example"}, {raw.DNS.ProxyServerNameserverPolicy, "x.example", "e.example"}} {
		if tc.policy.Len() != 2 || tc.policy.Oldest().Key != tc.first || tc.policy.Newest().Key != tc.last {
			t.Fatalf("policy order = %v, want %s, %s", tc.policy, tc.first, tc.last)
		}
	}
}
