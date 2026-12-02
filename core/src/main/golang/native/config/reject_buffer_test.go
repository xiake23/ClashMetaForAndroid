package config_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/metacubex/mihomo/adapter/outbound"
	"github.com/metacubex/mihomo/common/buf"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/sing/common/bufio"
)

func TestRejectWriteBufferReleasesOwnership(t *testing.T) {
	for _, adapter := range []*outbound.Reject{outbound.NewReject(), outbound.NewRejectDrop()} {
		t.Run(adapter.Name(), func(t *testing.T) {
			conn, err := adapter.DialContext(context.Background(), &C.Metadata{})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			buffer := buf.New()
			defer buffer.Release() // Clean up if the ownership assertion fails.
			if _, err := buffer.Write([]byte("test")); err != nil {
				t.Fatal(err)
			}
			if err := conn.WriteBuffer(buffer); !errors.Is(err, io.EOF) {
				t.Fatalf("WriteBuffer returned %v, want EOF", err)
			}
			if capacity := buffer.Cap(); capacity != 0 {
				t.Errorf("WriteBuffer returned with %d bytes of managed buffer capacity", capacity)
			}
			// Exercise the same buffered copy used by the TCP relay, including its
			// debug-mode ownership check on an unsuccessful write.
			if _, err := bufio.Copy(conn, bytes.NewReader([]byte("test"))); err != nil && !errors.Is(err, io.EOF) {
				t.Fatalf("copy to rejected connection: %v", err)
			}
		})
	}
}
