package config

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/dlclark/regexp2"

	"cfa/native/common"

	"github.com/metacubex/mihomo/common/utils"
	"github.com/metacubex/mihomo/config"
	C "github.com/metacubex/mihomo/constant"
)

func patchPlatform(cfg *config.RawConfig, profileDir string, overrides []string) {
	cfg.Interface = ""
	cfg.RoutingMark = 0
	if cfg.ExternalController != "" || cfg.ExternalControllerTLS != "" {
		cfg.ExternalUI = profileDir + "/ui"
	}

	cfg.Profile.StoreSelected = false
	cfg.Profile.StoreFakeIP = true

	cfg.Tun.Enable = false
	cfg.Tun.AutoRoute = false
	cfg.Tun.AutoDetectInterface = false
	patchListeners(cfg)
	patchDns(cfg, overrides)
}

func patchDns(cfg *config.RawConfig, overrides []string) {
	if !cfg.DNS.Enable {
		cfg.DNS = config.DefaultRawConfig().DNS
		cfg.DNS.NameServer = append([]string(nil), defaultNameServers...)
		cfg.DNS.EnhancedMode = C.DNSFakeIP
		cfg.DNS.FakeIPRange = defaultFakeIPRange
		cfg.DNS.FakeIPFilter = append([]string(nil), defaultFakeIPFilter...)

		cfg.ClashForAndroid.AppendSystemDNS = true
		// Android needs working DNS even when the subscription disables it.
		// Apply explicit app values on top of the fallback before enabling DNS.
		for _, source := range overrides {
			settings := struct {
				DNS *config.RawDNS             `json:"dns"`
				App *config.RawClashForAndroid `json:"clash-for-android"`
			}{&cfg.DNS, &cfg.ClashForAndroid}
			_ = json.Unmarshal([]byte(source), &settings)
		}
		cfg.DNS.Enable = true
	}

	if cfg.ClashForAndroid.AppendSystemDNS {
		for _, server := range cfg.DNS.NameServer {
			if server == "system://" {
				return
			}
		}

		cfg.DNS.NameServer = append(cfg.DNS.NameServer, "system://")
	}
}

func patchListeners(cfg *config.RawConfig) {
	newListeners := make([]map[string]any, 0, len(cfg.Listeners))
	for _, mapping := range cfg.Listeners {
		if proxyType, existType := mapping["type"].(string); existType {
			switch proxyType {
			case "tproxy", "redir", "tun":
				continue // remove those listeners which is not supported
			}
		}
		newListeners = append(newListeners, mapping)
	}
	cfg.Listeners = newListeners
}

func patchProviders(cfg *config.RawConfig, profileDir string) error {
	forEachProviders(cfg, func(index int, total int, key string, provider map[string]any, prefix string) {
		path, _ := provider["path"].(string)
		if len(path) > 0 {
			path = common.ResolveAsRoot(path)
		} else if url, ok := provider["url"].(string); ok {
			path = prefix + "/" + utils.MakeHash([]byte(url)).String() // same as C.GetPathByHash
		} else {
			return // both path and url are empty, maybe inline provider
		}
		provider["path"] = profileDir + "/providers/" + path
	})

	return nil
}

func validConfig(cfg *config.RawConfig, _ string) error {
	if len(cfg.Proxy) == 0 && len(cfg.ProxyProvider) == 0 {
		return errors.New("profile does not contain `proxies` or `proxy-providers`")
	}

	if _, err := regexp2.Compile(cfg.ClashForAndroid.UiSubtitlePattern, 0); err != nil {
		return fmt.Errorf("compile ui-subtitle-pattern: %s", err.Error())
	}

	return nil
}
