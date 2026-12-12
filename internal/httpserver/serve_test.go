package httpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServeGracefullyWaitsForActiveRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- Serve(ctx, listener, handler, 2*time.Second, nil, logger)
	}()

	responseDone := make(chan error, 1)
	go func() {
		response, requestErr := http.Get("http://" + listener.Addr().String())
		if requestErr != nil {
			responseDone <- requestErr
			return
		}
		_ = response.Body.Close()
		responseDone <- nil
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not reach handler")
	}
	cancel()

	select {
	case err := <-done:
		t.Fatalf("server stopped before active request completed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-responseDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("active request did not complete")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not shut down")
	}
}


func TestHTTPServerBoundsTotalRequestBodyReadTime(t *testing.T) {
	bodyRead := make(chan error, 1)
	handler := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		_, err := io.Copy(io.Discard, request.Body)
		bodyRead <- err
	})
	server := newHTTPServer(handler, 50*time.Millisecond)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(listener) }()
	connection, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		_ = server.Close()
		t.Fatal(err)
	}
	defer connection.Close()
	if _, err = io.WriteString(connection, "POST /upload HTTP/1.1\r\nHost: localhost\r\nContent-Length: 128\r\n\r\nx"); err != nil {
		_ = server.Close()
		t.Fatal(err)
	}
	select {
	case readErr := <-bodyRead:
		if readErr == nil {
			t.Fatal("incomplete slow request body unexpectedly completed")
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop reading the slow request body within the configured timeout")
	}
	_ = server.Close()
	select {
	case err = <-serveDone:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP server did not stop after timeout test")
	}
}
