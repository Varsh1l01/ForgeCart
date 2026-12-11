// Package grpcserver runs a gRPC service with the standard health-checking
// protocol, graceful shutdown and a "-healthcheck" probe mode used by Docker.
package grpcserver

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
)

// HandleHealthcheck exits the process with the health status of the server on
// port when the binary is invoked as "server -healthcheck". Call it first in main.
func HandleHealthcheck(port string) {
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		os.Exit(Probe("localhost:" + port))
	}
}

// Probe returns 0 if the gRPC server at addr reports SERVING, otherwise 1.
func Probe(addr string) int {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return 1
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil || resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		return 1
	}
	return 0
}

// Serve registers the service, the health service, listens on port and blocks
// until SIGINT/SIGTERM, then stops gracefully (in-flight RPCs finish, max 10s).
func Serve(name, port string, register func(*grpc.Server)) {
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		log.Fatalf("Failed to listen: %v", err)
	}

	server := grpc.NewServer(
		// Accept the clients' keepalive pings (see pkg/grpcclient).
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 5 * time.Second, PermitWithoutStream: true}),
	)
	register(server)
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, hs)

	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		log.Printf("Shutting down %s...", name)
		hs.Shutdown()
		done := make(chan struct{})
		go func() { server.GracefulStop(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			server.Stop()
		}
	}()

	log.Printf("%s starting on port %s", name, port)
	if err := server.Serve(listener); err != nil {
		log.Fatalf("Failed to serve: %v", err)
	}
}
