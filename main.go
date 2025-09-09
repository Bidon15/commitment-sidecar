// go.mod: require github.com/celestiaorg/celestia-node vX && github.com/celestiaorg/go-square vX

package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	blob "github.com/celestiaorg/celestia-node/blob"
	"github.com/celestiaorg/go-square/v2/share"
	"golang.org/x/sync/errgroup"
)

type commitReq struct {
	Namespace      string `json:"namespace"`    // hex or base64 (29 bytes)
	BlobBase64     string `json:"blobBase64"`   // raw blob
	ShareVersion   uint32 `json:"shareVersion"` // default 0
	NamespaceIsHex bool   `json:"namespaceIsHex"`
}
type commitResp struct {
	CommitmentBase64 string `json:"commitmentBase64"`
}

type errorResp struct {
	Error   string `json:"error"`
	Details string `json:"details,omitempty"`
}

func sendErrorJSON(w http.ResponseWriter, statusCode int, errorMsg, details string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	resp := errorResp{Error: errorMsg, Details: details}
	json.NewEncoder(w).Encode(resp)
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"status": "healthy"})
}

func commitHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req commitReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("Failed to decode request: %v", err)
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}

	var ns []byte
	var err error
	if req.NamespaceIsHex {
		ns, err = hex.DecodeString(req.Namespace)
	} else {
		ns, err = base64.StdEncoding.DecodeString(req.Namespace)
	}
	if err != nil {
		log.Printf("Failed to decode namespace: %v", err)
		http.Error(w, "Invalid namespace encoding", http.StatusBadRequest)
		return
	}
	if len(ns) != 29 {
		log.Printf("Invalid namespace length: %d, expected 29", len(ns))
		http.Error(w, "Namespace must be 29 bytes", http.StatusBadRequest)
		return
	}

	data, err := base64.StdEncoding.DecodeString(req.BlobBase64)
	if err != nil {
		log.Printf("Failed to decode blob base64: %v", err)
		http.Error(w, "Invalid blob base64 encoding", http.StatusBadRequest)
		return
	}

	// Build a blob struct for commitment calculation
	// Celestia namespace format: first byte is version, remaining 28 bytes are namespace ID

	namespaceVersion := ns[0] // First byte is the version
	namespaceID := ns[1:]     // Remaining 28 bytes are the namespace ID

	log.Printf("Creating namespace with version=%d, ID length=%d", namespaceVersion, len(namespaceID))

	namespace, nsErr := share.NewNamespace(namespaceVersion, namespaceID)
	if nsErr != nil {
		log.Printf("Failed to create namespace: %v (version=%d, ID=%x)", nsErr, namespaceVersion, namespaceID)
		details := fmt.Sprintf("Namespace version: %d, ID length: %d bytes. Expected: version 0-255, ID exactly 28 bytes", namespaceVersion, len(namespaceID))
		sendErrorJSON(w, http.StatusBadRequest, "Invalid namespace format", details)
		return
	}
	b, err := blob.NewBlob(uint8(req.ShareVersion), namespace, data, nil)
	if err != nil {
		log.Printf("Failed to create blob: %v", err)
		http.Error(w, "Failed to create blob", http.StatusBadRequest)
		return
	}

	// b.Commitment() returns the correct subtree commitment
	com := b.Commitment

	resp := commitResp{CommitmentBase64: base64.StdEncoding.EncodeToString(com)}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func main() {
	// Get port from environment variable, default to 8080 for container compatibility
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	// Create HTTP mux and add routes
	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/compute-commitment", commitHandler)

	// Add CORS middleware
	handler := corsMiddleware(mux)

	// Create HTTP server
	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Create context that can be cancelled
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use errgroup for structured concurrency
	g, gCtx := errgroup.WithContext(ctx)

	// Start HTTP server
	g.Go(func() error {
		log.Printf("Celestia commitment sidecar listening on :%s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	})

	// Handle shutdown signals
	g.Go(func() error {
		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

		select {
		case <-quit:
			log.Println("Received shutdown signal")
		case <-gCtx.Done():
			return gCtx.Err()
		}

		// Create shutdown context with timeout
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutdownCancel()

		log.Println("Shutting down server...")
		return srv.Shutdown(shutdownCtx)
	})

	// Wait for all goroutines to complete
	if err := g.Wait(); err != nil {
		log.Printf("Server error: %v", err)
		os.Exit(1)
	}

	log.Println("Server exited gracefully")
}
