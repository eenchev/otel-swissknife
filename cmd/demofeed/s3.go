package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

// s3Bucket is the bucket of demo/distributed/*.yaml.
const s3Bucket = "otel-swissknife"

type s3Server struct {
	srv  *http.Server
	addr string
}

// startS3 starts an S3 server on 127.0.0.1:port, with one empty bucket. It
// keeps the objects in memory and accepts all credentials.
func startS3(ctx context.Context, port int) (*s3Server, error) {
	backend := s3mem.New()
	if err := backend.CreateBucket(s3Bucket); err != nil {
		return nil, fmt.Errorf("s3 bucket: %w", err)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("s3 server: %w", err)
	}
	srv := &http.Server{Handler: gofakes3.New(backend).Server(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != http.ErrServerClosed {
			log.Printf("s3 server: %v", err)
		}
	}()
	return &s3Server{srv: srv, addr: ln.Addr().String()}, nil
}

func (s *s3Server) close() { _ = s.srv.Close() }
