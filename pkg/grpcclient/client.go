// Package grpcclient creates gRPC connections between services.
package grpcclient

import (
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/resolver/dns"
)

func init() {
	// Containers get a new IP when they are redeployed. Re-resolve quickly
	// (default: at most once every 30s) so clients find the new instance.
	dns.SetMinResolutionInterval(500 * time.Millisecond)
}

// serviceConfig retries calls that fail with UNAVAILABLE (peer restarting or
// redeployed with a new address: the failure triggers DNS re-resolution and
// the retry reaches the new instance). UNAVAILABLE means the call was not
// processed, so retrying it is safe.
const serviceConfig = `{
  "loadBalancingConfig": [{"round_robin": {}}],
  "methodConfig": [{
    "name": [{}],
    "timeout": "30s",
    "retryPolicy": {
      "maxAttempts": 4,
      "initialBackoff": "0.1s",
      "maxBackoff": "1s",
      "backoffMultiplier": 2,
      "retryableStatusCodes": ["UNAVAILABLE"]
    }
  }]
}`

// New returns a client connection to addr (host:port, resolved via DNS).
func New(addr string) (*grpc.ClientConn, error) {
	return grpc.NewClient("dns:///"+addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(serviceConfig),
		// Detect dead connections (peer gone without closing the socket).
		grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                10 * time.Second,
			Timeout:             3 * time.Second,
			PermitWithoutStream: true,
		}),
		grpc.WithConnectParams(grpc.ConnectParams{
			Backoff:           backoff.Config{BaseDelay: 100 * time.Millisecond, Multiplier: 1.6, Jitter: 0.2, MaxDelay: 2 * time.Second},
			MinConnectTimeout: 3 * time.Second,
		}),
	)
}
