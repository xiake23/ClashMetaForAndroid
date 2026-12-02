package config

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestURLRefreshRebuildsExtensionsFromSource(t *testing.T) {
	const subscription = "dns: {enable: true, enhanced-mode: redir-host, nameserver: [1.1.1.1]}\nproxies: [{name: Local, type: direct}]\nrules: ['DOMAIN,%s,DIRECT', 'MATCH,DIRECT']\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, subscription, strings.TrimPrefix(r.URL.Path, "/"))
	}))
	defer server.Close()

	dir := isolatedProfile(t, nil)
	ext := Extensions{
		Name:         "A",
		GlobalScript: `function main(c) { c.rules.unshift('DOMAIN,global.test,DIRECT'); return c }`,
		ProfileScript: `function main(c, name) {
			if (name === 'A') c.rules.unshift('DOMAIN,local.test,DIRECT')
			return c
		}`,
	}
	for _, domain := range []string{"first.test", "updated.test"} {
		if err := FetchAndValid(dir, server.URL+"/"+domain, true, ext, func(string) {}); err != nil {
			t.Fatal(err)
		}
		want := []string{"DOMAIN,local.test,DIRECT", "DOMAIN,global.test,DIRECT", "DOMAIN," + domain + ",DIRECT", "MATCH,DIRECT"}
		for i := 0; i < 2; i++ {
			raw, err := UnmarshalAndPatch(dir, ext)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(raw.Rule, want) {
				t.Fatalf("reload rules %v, want %v", raw.Rule, want)
			}
		}
		source, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
		if err != nil || string(source) != fmt.Sprintf(subscription, domain) {
			t.Fatalf("stored subscription = %q, err = %v", source, err)
		}
	}

	broken := ext
	broken.ProfileMerge = `rules: ["INVALID,invalid"]`
	if err := Validate(dir, broken); err == nil {
		t.Fatal("accepted an invalid candidate")
	}
	if err := Validate(dir, ext); err != nil {
		t.Fatalf("original extensions failed after rejected edit: %v", err)
	}
}
