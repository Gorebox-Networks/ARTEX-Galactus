package archivestore

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/Autumn-27/artex/netroute"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// The SDK brings its own dialer. In Tor mode the archive bucket must still be
// reached through Tor and never from the address of the host.
func TestS3GoesThroughTor(t *testing.T) {
	tor, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tor.Close()
	reached := make(chan struct{}, 16)
	go func() {
		for {
			c, err := tor.Accept()
			if err != nil {
				return
			}
			reached <- struct{}{}
			_ = c.Close()
		}
	}()
	defer netroute.SetForTest(netroute.ModeTor, tor.Addr().String(), "")()

	store, err := New(Config{Endpoint: "https://s3.example.com", Bucket: "test", AccessKey: "test", SecretKey: "test", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := store.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(store.bucket)}); err == nil {
		t.Fatal("request succeeded through a proxy that hangs up")
	}
	select {
	case <-reached:
	default:
		t.Fatal("the S3 client did not connect to the Tor proxy")
	}
}
