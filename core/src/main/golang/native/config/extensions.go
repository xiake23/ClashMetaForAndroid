package config

import (
	"fmt"
	"io"
	"maps"
	"reflect"
	"strings"

	"github.com/metacubex/mihomo/common/orderedmap"
	"go.yaml.in/yaml/v3"
)

type Extensions struct {
	Name, GlobalMerge, GlobalScript, ProfileMerge, ProfileScript string
}

func ValidateExtensionSource(source string, script bool) error {
	if strings.TrimSpace(source) == "" {
		return nil
	}
	if script {
		return compileExtensionScript(source)
	}
	_, err := parseMerge(source)
	return err
}

// Mihomo evaluates these policies in declaration order. Keep that order across
// the generic maps used by the extension interface.
type policyMap = orderedmap.OrderedMap[string, any]

type dnsPolicies struct {
	Nameservers  *policyMap `yaml:"nameserver-policy" json:"nameserver-policy"`
	ProxyServers *policyMap `yaml:"proxy-server-nameserver-policy" json:"proxy-server-nameserver-policy"`
}

func (p dnsPolicies) apply(dns map[string]any) {
	if p.Nameservers != nil {
		dns["nameserver-policy"] = p.Nameservers
	}
	if p.ProxyServers != nil {
		dns["proxy-server-nameserver-policy"] = p.ProxyServers
	}
}

func parseMerge(source string) (map[string]any, error) {
	if err := checkExtensionSource(source); err != nil {
		return nil, err
	}
	decoder := yaml.NewDecoder(strings.NewReader(source))
	var patch map[string]yaml.Node
	if err := decoder.Decode(&patch); err != nil {
		return nil, err
	}
	if patch == nil {
		return nil, fmt.Errorf("expected a YAML mapping")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("expected one YAML document")
	}
	normalized := make(map[string]any, len(patch))
	for key, value := range patch {
		key = strings.ToLower(key)
		if _, exists := normalized[key]; exists {
			return nil, fmt.Errorf("duplicate top-level YAML key %q after case normalization", key)
		}
		var entry any
		if err := value.Decode(&entry); err != nil {
			return nil, err
		}
		if fields, ok := entry.(map[string]any); ok && key == "dns" {
			var policies dnsPolicies
			if err := value.Decode(&policies); err != nil {
				return nil, err
			}
			policies.apply(fields)
		}
		normalized[key] = entry
	}
	return normalized, nil
}

// Merge mapping entries recursively. Lists, scalars, and explicit nulls replace
// the previous value. Allocate fresh maps so a script cannot mutate an override.
func mergeFields(dst, patch map[string]any) {
	for key, value := range patch {
		if policy, ok := value.(*policyMap); ok {
			merged := orderedmap.New[string, any]()
			previous, _ := dst[key].(*policyMap)
			for entry := previous.Oldest(); entry != nil; entry = entry.Next() {
				merged.Set(entry.Key, entry.Value)
			}
			for entry := policy.Oldest(); entry != nil; entry = entry.Next() {
				merged.Set(entry.Key, entry.Value)
			}
			dst[key] = merged
		} else if child, ok := value.(map[string]any); ok {
			target, _ := dst[key].(map[string]any)
			if target == nil {
				target = make(map[string]any)
			}
			mergeFields(target, child)
			dst[key] = target
		} else {
			dst[key] = value
		}
	}
}

func mergeExtension(doc, patch map[string]any) {
	for key, value := range patch {
		if key == "sub-rules" {
			if groups, ok := value.(map[string]any); ok {
				base, _ := doc[key].(map[string]any)
				merged := maps.Clone(base)
				if merged == nil {
					merged = make(map[string]any)
				}
				for name, rules := range groups {
					merged[name] = mergeRuleValue(base[name], rules)
				}
				doc[key] = merged
				continue
			}
		}
		if key == "rules" {
			doc[key] = mergeRuleValue(doc[key], value)
		} else {
			doc[key] = extendValue(doc[key], value)
		}
	}
}

// Extension merging is additive. Application-owned fields use mergeFields so
// that app-managed values (including whole lists) can still be restored exactly.
func extendValue(base, patch any) any {
	switch overlay := patch.(type) {
	case map[string]any:
		old, _ := base.(map[string]any)
		out := make(map[string]any, len(old)+len(overlay))
		maps.Copy(out, old)
		for key, value := range overlay {
			out[key] = extendValue(old[key], value)
		}
		return out
	case *policyMap:
		out := orderedmap.New[string, any]()
		old, _ := base.(*policyMap)
		for p := old.Oldest(); p != nil; p = p.Next() {
			out.Set(p.Key, p.Value)
		}
		for p := overlay.Oldest(); p != nil; p = p.Next() {
			previous, _ := out.Get(p.Key)
			out.Set(p.Key, extendValue(previous, p.Value))
		}
		return out
	case []any:
		return extendList(sequence(base), overlay)
	default:
		return patch
	}
}

func sequence(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case []string: // Values injected from the typed Android DNS configuration.
		items := make([]any, len(v))
		for i := range v {
			items[i] = v[i]
		}
		return items
	case []map[string]any: // Platform-filtered listeners.
		items := make([]any, len(v))
		for i := range v {
			items[i] = v[i]
		}
		return items
	}
	return nil
}

func itemName(item any) string {
	fields, _ := item.(map[string]any)
	name, _ := fields["name"].(string)
	return name
}

func extendList(base, overlay []any) []any {
	out := make([]any, len(base), len(base)+len(overlay))
	copy(out, base)
	named := make(map[string]int)
	scalars := make(map[any]bool)
	for i, item := range base {
		if name := itemName(item); name != "" {
			named[name] = i
		} else if item == nil || reflect.TypeOf(item).Comparable() {
			scalars[item] = true
		}
	}
	for _, item := range overlay {
		if name := itemName(item); name != "" {
			if index, exists := named[name]; exists {
				out[index] = extendValue(out[index], item)
				continue
			}
			named[name] = len(out)
		} else if item == nil || reflect.TypeOf(item).Comparable() {
			if scalars[item] {
				continue
			}
			scalars[item] = true
		} else if containsItem(out, item) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func containsItem(items []any, candidate any) bool {
	for _, item := range items {
		if reflect.DeepEqual(item, candidate) {
			return true
		}
	}
	return false
}

// Mihomo stops at the first matching rule. Keep rules within each layer in
// order, and use the highest-priority MATCH only after all specific rules.
func mergeRuleValue(base, patch any) any {
	overlay, ok := patch.([]any)
	if !ok {
		return patch
	}
	existing := sequence(base)
	if len(overlay) == 0 && existing != nil {
		return existing
	}
	out := make([]any, 0, len(existing)+len(overlay))
	promoted := make(map[string]bool)
	var fallback string
	for layer, list := range [][]any{overlay, existing} {
		for _, item := range list {
			if rule, ok := item.(string); ok {
				kind, _, _ := strings.Cut(rule, ",")
				if strings.EqualFold(strings.TrimSpace(kind), "MATCH") {
					if fallback == "" {
						fallback = rule
					}
					continue
				}
				if promoted[rule] {
					continue
				}
				// Keep the original subscription intact, including its repeated
				// rules, except for entries already promoted by this extension.
				if layer == 0 {
					promoted[rule] = true
				}
			}
			out = append(out, item)
		}
	}
	if fallback != "" {
		out = append(out, fallback)
	}
	return out
}

func (e Extensions) apply(doc map[string]any) (map[string]any, error) {
	for _, stage := range []struct{ name, merge, script string }{
		{"global", e.GlobalMerge, e.GlobalScript}, {"profile", e.ProfileMerge, e.ProfileScript},
	} {
		if strings.TrimSpace(stage.merge) != "" {
			patch, err := parseMerge(stage.merge)
			if err != nil {
				return nil, fmt.Errorf("%s YAML: %w", stage.name, err)
			}
			mergeExtension(doc, patch)
		}
		if strings.TrimSpace(stage.script) != "" {
			result, err := runExtensionScript(stage.script, doc, e.Name)
			if err != nil {
				return nil, fmt.Errorf("%s JavaScript: %w", stage.name, err)
			}
			if result == nil {
				return nil, fmt.Errorf("%s JavaScript: expected a configuration object", stage.name)
			}
			doc = result
		}
	}
	return doc, nil
}
