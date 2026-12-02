package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	quickjs "github.com/go-quickjs/go-quickjs"
	"github.com/metacubex/mihomo/common/orderedmap"
)

const (
	extensionSourceUnits = 128 * 1024 // Kotlin String.length counts UTF-16 code units.
	extensionConfigBytes = 8 << 20
	extensionHeapBytes   = 64 << 20
	extensionTimeout     = 2 * time.Second
)

func checkExtensionSource(source string) error {
	units := 0
	for _, r := range source {
		units++
		if r > 0xffff {
			units++
		}
		if units > extensionSourceUnits {
			return errors.New("extension exceeds 128 Ki UTF-16 code units")
		}
	}
	if !utf8.ValidString(source) {
		return errors.New("extension contains invalid UTF-8")
	}
	return nil
}

func compileExtensionScript(source string) error {
	if err := checkExtensionSource(source); err != nil {
		return err
	}
	_, err := quickjs.Compile("extension.js", source)
	return err
}

func runExtensionScript(source string, config map[string]any, profileName string) (map[string]any, error) {
	if err := checkExtensionSource(source); err != nil {
		return nil, err
	}
	if config == nil {
		return nil, errors.New("expected an input configuration object")
	}
	if len(profileName) > extensionConfigBytes {
		return nil, errors.New("profile name exceeds size limit")
	}
	input, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	if len(input) > extensionConfigBytes {
		return nil, errors.New("input configuration exceeds 8 MiB")
	}

	ctx, cancel := context.WithTimeout(context.Background(), extensionTimeout)
	defer cancel()
	rt := quickjs.New(quickjs.WithMemoryLimit(extensionHeapBytes), quickjs.WithMaxCallDepth(512))
	defer rt.Close()

	// Capture the intrinsics before loading user code. Only strings cross into
	// the fresh runtime, so mutating the JS config cannot change its Go input.
	invoke, err := rt.EvalContext(ctx, `((parse, stringify, isArray) => (input, name) => {
		if (typeof main !== "function") throw new TypeError("expected main(config, profileName)")
		const result = main(parse(input), name)
		if (result === null || typeof result !== "object" || isArray(result) || typeof result.then === "function")
			throw new TypeError("main must return a configuration object synchronously")
		return stringify(result)
	})(JSON.parse, JSON.stringify, Array.isArray)`)
	if err != nil {
		return nil, err
	}
	if _, err := rt.EvalFileContext(ctx, "extension.js", source); err != nil {
		return nil, err
	}
	value, err := invoke.CallContext(ctx, string(input), profileName)
	if err != nil {
		return nil, err
	}
	if !value.IsString() {
		return nil, errors.New("main returned an unserializable configuration")
	}
	output := value.String()
	if len(output) > extensionConfigBytes {
		return nil, errors.New("output configuration exceeds 8 MiB")
	}
	configOut, err := decodeExtensionObject([]byte(output), false)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return configOut, nil
}

// DNS policy precedence follows JS property order. Keep the raw object bytes
// until those two fields reach mihomo's ordered decoder.
func decodeExtensionObject(data []byte, dns bool) (map[string]any, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return nil, errors.New("serialized configuration must be a JSON object")
	}
	out := make(map[string]any, len(fields))
	for key, raw := range fields {
		var value any
		var err error
		switch {
		case raw[0] == '{' && !dns && key == "dns":
			value, err = decodeExtensionObject(raw, true)
		case raw[0] == '{' && dns && (key == "nameserver-policy" || key == "proxy-server-nameserver-policy"):
			policy := orderedmap.New[string, any]()
			err = json.Unmarshal(raw, policy)
			value = policy
		default:
			err = json.Unmarshal(raw, &value)
		}
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", key, err)
		}
		out[key] = value
	}
	return out, nil
}
