package main

import (
	"context"
	"crypto/subtle"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/studio"
)

func runStudio(args []string) error {
	fs := flag.NewFlagSet("studio", flag.ContinueOnError)
	addr := fs.String("addr", ":8090", "Studio HTTP listen address")
	token := fs.String("token", "", "Optional Bearer token protecting /api/v1/* endpoints")
	demo := fs.Bool("demo", false, "Use built-in demo data instead of real runtime adapters")
	dataDir := fs.String("data-dir", ".synth-studio", "Studio local data directory")
	checkpointDB := fs.String("checkpoint-db", ".synth/checkpoint.db", "Read-only SQLite checkpoint database path")
	evalDir := fs.String("eval-dir", ".synth/evals", "Directory containing eval JSON reports")
	wasmDir := fs.String("wasm-dir", ".synth/wasm", "Directory containing local WASM tool artifacts")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}

	handler, cleanup := studio.BuildDefaultHandler(studio.ServerConfig{
		DataDir:      *dataDir,
		CheckpointDB: *checkpointDB,
		EvalDir:      *evalDir,
		WasmDir:      *wasmDir,
		Demo:         *demo,
	})
	defer func() { _ = cleanup() }()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           wrapStudioAuth(handler, *token),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Printf("Synth Studio DevUI listening on http://%s\n", displayStudioAddr(*addr))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		return err
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}

func displayStudioAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "localhost" + addr
	}
	return addr
}

func wrapStudioAuth(next http.Handler, token string) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		expected := "Bearer " + token
		got := r.Header.Get("Authorization")
		if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
