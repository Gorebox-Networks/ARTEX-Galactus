package server

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"

	"github.com/Autumn-27/artex/netroute"
)

// A global proxy that is the Tor SOCKS endpoint itself must not be reported
// as a proxy that bypasses Tor.
func TestWarnProxyBypassesTorRecognisesTorItself(t *testing.T) {
	defer netroute.SetForTest(netroute.ModeTor, "tor:9050", "")()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	defer func() { torProxyWarned = sync.Map{} }()
	torProxyWarned = sync.Map{}

	warnProxyBypassesTor("socks5://TOR:9050")
	if got := buf.String(); !strings.Contains(got, "is the Tor SOCKS endpoint") || strings.Contains(got, "real address") {
		t.Fatalf("Tor endpoint as global proxy logged %q", got)
	}

	buf.Reset()
	warnProxyBypassesTor("http://squid:3128")
	if got := buf.String(); !strings.Contains(got, "real address") {
		t.Fatalf("internal non-Tor proxy should still warn, got %q", got)
	}
}
