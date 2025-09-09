package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/celestiaorg/go-square/v2/share"
)

func TestNamespaceValidation(t *testing.T) {
	tests := []struct {
		name           string
		namespace      string
		namespaceIsHex bool
		expectError    bool
		description    string
	}{
		{
			name:           "Original failing namespace from Node.js",
			namespace:      "00000000000000000000000000000000000000a55216c428a9f8992081",
			namespaceIsHex: true,
			expectError:    false,
			description:    "The exact namespace that was failing from your Node.js app",
		},
		{
			name:           "Test minimal namespace",
			namespace:      "0000000000000000000000000000000000000001000000000000000000",
			namespaceIsHex: true,
			expectError:    false,
			description:    "Minimal test namespace from your logs",
		},
		{
			name:           "All zeros namespace",
			namespace:      "0000000000000000000000000000000000000000000000000000000000",
			namespaceIsHex: true,
			expectError:    false,
			description:    "All zeros should be valid",
		},
		{
			name:           "Too short namespace",
			namespace:      "00000000000000000000000000000000000000a55216c428a9f89920",
			namespaceIsHex: true,
			expectError:    true,
			description:    "Should fail - only 28 bytes instead of 29",
		},
		{
			name:           "Too long namespace",
			namespace:      "00000000000000000000000000000000000000a55216c428a9f8992081FF",
			namespaceIsHex: true,
			expectError:    true,
			description:    "Should fail - 30 bytes instead of 29",
		},
		{
			name:           "Base64 encoded namespace",
			namespace:      "AAAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAA=", // 29 bytes in base64
			namespaceIsHex: false,
			expectError:    false,
			description:    "Base64 encoded namespace should work",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test the namespace parsing directly first
			var ns []byte
			var err error

			if tt.namespaceIsHex {
				ns, err = hex.DecodeString(tt.namespace)
			} else {
				ns, err = base64.StdEncoding.DecodeString(tt.namespace)
			}

			if err != nil {
				if !tt.expectError {
					t.Fatalf("Failed to decode namespace: %v", err)
				}
				return // Expected error during decoding
			}

			if len(ns) != 29 {
				if !tt.expectError {
					t.Fatalf("Expected 29 bytes, got %d", len(ns))
				}
				return // Expected error due to length
			}

			// Test Celestia namespace creation
			namespaceVersion := ns[0]
			namespaceID := ns[1:]

			t.Logf("Testing %s:", tt.description)
			t.Logf("  Namespace version: %d", namespaceVersion)
			t.Logf("  Namespace ID length: %d", len(namespaceID))
			t.Logf("  Namespace ID (hex): %x", namespaceID)

			namespace, nsErr := share.NewNamespace(namespaceVersion, namespaceID)
			if nsErr != nil {
				if !tt.expectError {
					t.Fatalf("Failed to create Celestia namespace: %v", nsErr)
				}
				t.Logf("  Expected error: %v", nsErr)
				return
			}

			if tt.expectError {
				t.Fatalf("Expected error but namespace creation succeeded")
			}

			t.Logf("  ✅ Namespace created successfully: %v", namespace)
		})
	}
}

func TestCommitmentEndToEnd(t *testing.T) {
	// Test the exact request that was failing
	requestBody := commitReq{
		Namespace:      "00000000000000000000000000000000000000a55216c428a9f8992081",
		BlobBase64:     "dDMtc3RhY2staGVsbG8=", // "t3-stack-hello" in base64
		ShareVersion:   0,
		NamespaceIsHex: true,
	}

	// Create a test request
	body, err := json.Marshal(requestBody)
	if err != nil {
		t.Fatalf("Failed to marshal request: %v", err)
	}

	req := httptest.NewRequest("POST", "/compute-commitment", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	// Create a response recorder
	w := httptest.NewRecorder()

	// Call our handler
	commitHandler(w, req)

	// Check the response
	resp := w.Result()
	defer resp.Body.Close()

	t.Logf("Response status: %d", resp.StatusCode)
	t.Logf("Response headers: %v", resp.Header)

	if resp.StatusCode != http.StatusOK {
		// Read error response
		var errorResp errorResp
		if err := json.NewDecoder(resp.Body).Decode(&errorResp); err != nil {
			t.Fatalf("Failed to decode error response: %v", err)
		}
		t.Fatalf("Expected success but got error: %s - %s", errorResp.Error, errorResp.Details)
	}

	// Read success response
	var commitResp commitResp
	if err := json.NewDecoder(resp.Body).Decode(&commitResp); err != nil {
		t.Fatalf("Failed to decode success response: %v", err)
	}

	t.Logf("✅ Commitment calculated successfully!")
	t.Logf("Commitment (base64): %s", commitResp.CommitmentBase64)

	// Verify the commitment is not empty
	if commitResp.CommitmentBase64 == "" {
		t.Fatalf("Commitment should not be empty")
	}

	// Verify we can decode the commitment
	commitment, err := base64.StdEncoding.DecodeString(commitResp.CommitmentBase64)
	if err != nil {
		t.Fatalf("Failed to decode commitment: %v", err)
	}

	t.Logf("Commitment (hex): %x", commitment)
	t.Logf("Commitment length: %d bytes", len(commitment))
}

func TestHealthEndpoint(t *testing.T) {
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()

	healthHandler(w, req)

	resp := w.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", resp.StatusCode)
	}

	var healthResp map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&healthResp); err != nil {
		t.Fatalf("Failed to decode health response: %v", err)
	}

	if healthResp["status"] != "healthy" {
		t.Fatalf("Expected status 'healthy', got '%s'", healthResp["status"])
	}

	t.Logf("✅ Health endpoint working correctly")
}

func TestCORSHeaders(t *testing.T) {
	// Create a simple request
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()

	// Apply CORS middleware
	handler := corsMiddleware(http.HandlerFunc(healthHandler))
	handler.ServeHTTP(w, req)

	resp := w.Result()
	defer resp.Body.Close()

	// Check CORS headers
	expectedHeaders := map[string]string{
		"Access-Control-Allow-Origin":  "*",
		"Access-Control-Allow-Methods": "GET, POST, OPTIONS",
		"Access-Control-Allow-Headers": "Content-Type",
	}

	for header, expectedValue := range expectedHeaders {
		if got := resp.Header.Get(header); got != expectedValue {
			t.Errorf("Expected %s header to be '%s', got '%s'", header, expectedValue, got)
		}
	}

	t.Logf("✅ CORS headers set correctly")
}
