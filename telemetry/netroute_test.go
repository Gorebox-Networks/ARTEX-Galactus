package telemetry

import (
	"context"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/Autumn-27/artex/netroute"
)

// In tor mode the OTLP exporter must reach an outside collector through the
// Tor SOCKS proxy: the exporter's own transport would dial it directly.
func TestExporterUsesTorInTorMode(t *testing.T) {
	clearOTelEnv(t)
	socks, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socks.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		c, err := socks.Accept()
		if err != nil {
			return
		}
		accepted <- struct{}{}
		c.Close()
	}()
	defer netroute.SetForTest(netroute.ModeTor, socks.Addr().String(), "")()

	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://collector.example.test:4318/v1/traces")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	exp, err := otlptracehttp.New(ctx, append(exporterOptions(), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))...)
	if err != nil {
		t.Fatal(err)
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	_, span := tp.Tracer("test").Start(ctx, "probe")
	span.End()

	select {
	case <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("the exporter did not connect through the Tor SOCKS address")
	}
}

// Direct mode leaves the exporter's own transport alone.
func TestExporterOptionsDirectMode(t *testing.T) {
	defer netroute.SetForTest(netroute.ModeDirect, "", "")()
	if opts := exporterOptions(); len(opts) != 0 {
		t.Fatalf("direct mode options = %d, want none", len(opts))
	}
}
