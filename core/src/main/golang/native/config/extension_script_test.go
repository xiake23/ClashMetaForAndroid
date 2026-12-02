package config

import (
	"context"
	"errors"
	"strings"
	"testing"

	quickjs "github.com/go-quickjs/go-quickjs"
	"github.com/metacubex/mihomo/common/orderedmap"
)

func TestCompileExtensionScript(t *testing.T) {
	for _, source := range []string{`throw "never run"`, `while (true) {}`, `const noMainYet = 1`} {
		if err := compileExtensionScript(source); err != nil {
			t.Fatal(err)
		}
	}
	// The comment delimiters count too. Each non-BMP character uses two units.
	atLimit := "//" + strings.Repeat("😀", extensionSourceUnits/2-1)
	if err := compileExtensionScript(atLimit); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{atLimit + "a", `function main( {`, "\xff"} {
		if err := compileExtensionScript(source); err == nil {
			t.Fatal("accepted invalid or oversized source")
		}
	}
}

func TestRunExtensionScript(t *testing.T) {
	child := map[string]any{"value": "original"}
	input := map[string]any{"child": child, "__proto__": "data"}
	const name = "订阅 '\"\\\n😀"
	source := `const main = (cfg, name) => {
		cfg.child.value = name
		return {name: cfg.child.value, proto: cfg.__proto__, list: [false, null, 3]}
	}`
	got, err := runExtensionScript(source, input, name)
	if err != nil || got["name"] != name || got["proto"] != "data" || child["value"] != "original" {
		t.Fatalf("result %v, input %v, error %v", got, input, err)
	}
	values := got["list"].([]any)
	if len(values) != 3 || values[0] != false || values[1] != nil || values[2] != float64(3) {
		t.Fatalf("incorrect JSON round trip: %#v", values)
	}
}

func TestExtensionScriptSandbox(t *testing.T) {
	const source = `function main(cfg) {
		for (const key of ["require", "process", "fetch", "XMLHttpRequest", "WebSocket", "Deno",
			"Bun", "readFile", "std", "os", "setTimeout", "host", "Go"]) {
			if (typeof globalThis[key] !== "undefined") throw Error(key)
		}
		if (globalThis.seen) throw Error("reused runtime")
		globalThis.seen = true
		JSON.stringify = () => "null"
		return cfg
	}`
	for i := 0; i < 2; i++ {
		if _, err := runExtensionScript(source, map[string]any{}, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtensionScriptDNSPolicyOrder(t *testing.T) {
	policy := orderedmap.New[string, any]()
	policy.Set("z", "first")
	policy.Set("a", "second")
	config := map[string]any{"dns": map[string]any{"nameserver-policy": policy}}
	result, err := runExtensionScript(`function main(c) {
		c.dns["proxy-server-nameserver-policy"] = { ...c.dns["nameserver-policy"], b: "third" }
		return c
	}`, config, "")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"nameserver-policy": "za", "proxy-server-nameserver-policy": "zab"} {
		got := result["dns"].(map[string]any)[key].(*orderedmap.OrderedMap[string, any])
		var keys string
		for p := got.Oldest(); p != nil; p = p.Next() {
			keys += p.Key
		}
		if keys != want {
			t.Errorf("%s keys = %q, want %q", key, keys, want)
		}
	}
}

func TestExtensionScriptErrors(t *testing.T) {
	for _, source := range []string{
		`const x = 1`, `const main = 42`, `function main() { throw Error("failed") }`,
		`async function main() { return {} }`, `function main() { return [] }`,
		`function main() {}`, `function main() { return null }`, `function main() { return 4 }`,
		`function main() { const x = {}; x.cycle = x; return x }`,
		`function main() { return { toJSON() { return null } } }`,
		`function main() { return { get x() { throw Error("getter") } } }`,
		`function main() { return { huge: "a".repeat(8 * 1024 * 1024) } }`,
	} {
		if got, err := runExtensionScript(source, map[string]any{}, ""); err == nil || got != nil {
			t.Errorf("%s returned %v, error %v", source, got, err)
		}
	}
	if _, err := runExtensionScript(`function main(c){return c}`, map[string]any{"large": strings.Repeat("x", extensionConfigBytes)}, ""); err == nil {
		t.Error("accepted oversized input")
	}
}

func TestExtensionScriptDeadline(t *testing.T) {
	for name, source := range map[string]string{
		"load":      `while (true) {}`,
		"call":      `function main() { while (true) {} }`,
		"serialize": `function main() { return {toJSON() { while (true) {} }} }`,
		"wait":      `function main() { Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0) }`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := runExtensionScript(source, map[string]any{}, ""); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("expected timeout, got %v", err)
			}
		})
	}
}

func TestExtensionScriptHeapLimit(t *testing.T) {
	_, err := runExtensionScript(`function main() { return {data: new ArrayBuffer(128 << 20)} }`, map[string]any{}, "")
	if !errors.Is(err, quickjs.ErrMemoryLimit) {
		t.Fatalf("expected runtime memory limit, got %v", err)
	}
}
