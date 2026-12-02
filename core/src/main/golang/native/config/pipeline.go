package config

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/metacubex/mihomo/common/yaml"
	"github.com/metacubex/mihomo/component/age"
	"github.com/metacubex/mihomo/config"
	"github.com/metacubex/mihomo/log"
)

func enhanceConfig(data []byte, profileDir string, ext Extensions, overrides []string) (*config.RawConfig, error) {
	plain, err := age.DecryptBytes(data)
	if err != nil {
		return nil, fmt.Errorf("decrypt config error: %w", err)
	}
	raw := config.DefaultRawConfig()
	if err := yaml.Unmarshal(plain, raw); err != nil {
		return nil, err
	}
	raw.ExternalController, raw.ExternalControllerTLS = "", ""
	for _, source := range overrides {
		if err := json.Unmarshal([]byte(source), raw); err != nil {
			log.Warnln("Apply configuration override: %s", err)
		}
	}
	dnsFallback := !raw.DNS.Enable
	patchPlatform(raw, profileDir, overrides)
	if strings.TrimSpace(ext.GlobalMerge) == "" && strings.TrimSpace(ext.GlobalScript) == "" && strings.TrimSpace(ext.ProfileMerge) == "" && strings.TrimSpace(ext.ProfileScript) == "" {
		return raw, nil
	}

	// Read the original mapping so scripts retain custom fields and see provider
	// paths relative to the profile. The typed config supplies Android's values.
	doc := make(map[string]any)
	if err := yaml.Unmarshal(plain, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = make(map[string]any)
	}
	owned := appOwnedFields(raw, overrides)
	mergeFields(doc, owned)
	if dnsFallback {
		defaults, err := yaml.Marshal(raw.DNS)
		if err != nil {
			return nil, err
		}
		var dns map[string]any
		if err := yaml.Unmarshal(defaults, &dns); err != nil {
			return nil, err
		}
		doc["dns"] = dns
		mergeFields(doc, map[string]any{"clash-for-android": map[string]any{"append-system-dns": raw.ClashForAndroid.AppendSystemDNS}})
	} else if raw.ClashForAndroid.AppendSystemDNS {
		mergeFields(doc, map[string]any{"dns": map[string]any{"nameserver": raw.DNS.NameServer}})
	}
	if _, ok := doc["listeners"]; ok {
		doc["listeners"] = raw.Listeners
	}
	if dns, ok := doc["dns"].(map[string]any); ok {
		dnsPolicies{raw.DNS.NameServerPolicy, raw.DNS.ProxyServerNameserverPolicy}.apply(dns)
	}
	doc, err = ext.apply(doc)
	if err != nil {
		return nil, err
	}
	mergeFields(doc, owned)
	encoded, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	raw, err = config.UnmarshalRawConfig(encoded)
	if err != nil {
		return nil, err
	}
	patchPlatform(raw, profileDir, overrides)
	return raw, nil
}

func appOwnedFields(raw *config.RawConfig, overrides []string) map[string]any {
	owned := map[string]any{}
	for _, source := range overrides {
		fields, err := decodeExtensionObject([]byte(source), false)
		if err == nil {
			if dns, ok := fields["dns"].(map[string]any); ok {
				if _, explicit := dns["enable"]; explicit {
					dns["enable"] = raw.DNS.Enable
				}
			}
			mergeFields(owned, fields)
		}
	}
	fixed := map[string]any{
		"interface-name": raw.Interface, "routing-mark": raw.RoutingMark,
		"external-controller": raw.ExternalController, "external-controller-tls": raw.ExternalControllerTLS,
		"tun":     map[string]any{"enable": raw.Tun.Enable, "auto-route": raw.Tun.AutoRoute, "auto-detect-interface": raw.Tun.AutoDetectInterface},
		"profile": map[string]any{"store-selected": raw.Profile.StoreSelected, "store-fake-ip": raw.Profile.StoreFakeIP},
	}
	if raw.ExternalController != "" || raw.ExternalControllerTLS != "" {
		fixed["external-ui"] = raw.ExternalUI
	}
	mergeFields(owned, fixed)
	return owned
}
