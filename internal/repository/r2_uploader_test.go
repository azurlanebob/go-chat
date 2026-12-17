package repository_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestCloudflareR2UploaderPutObjectSigV4(t *testing.T) {
	var (
		gotMethod      string
		gotPath        string
		gotAuth        string
		gotContentType string
		gotPayloadHash string
		gotBody        []byte
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		gotPayloadHash = r.Header.Get("x-amz-content-sha256")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	uploader := repository.NewCloudflareR2Uploader("acct123", "ak_test", "sk_test", "azurlane-assets", "https://cdn.azurlane.uk")
	uploader.SetEndpointForTest(srv.URL)

	payload := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	publicURL, err := uploader.PutObject(context.Background(), "npcs/npc-dyn-1/570241110_01TEST.png", "image/png", payload)
	if err != nil {
		t.Fatalf("PutObject failed: %v", err)
	}
	if publicURL != "https://cdn.azurlane.uk/npcs/npc-dyn-1/570241110_01TEST.png" {
		t.Fatalf("unexpected publicURL: %s", publicURL)
	}
	if gotMethod != http.MethodPut || gotPath != "/azurlane-assets/npcs/npc-dyn-1/570241110_01TEST.png" {
		t.Fatalf("unexpected method/path: %s %s", gotMethod, gotPath)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=ak_test/") || !strings.Contains(gotAuth, "SignedHeaders=content-type;host;x-amz-content-sha256;x-amz-date") {
		t.Fatalf("unexpected SigV4 Authorization header: %s", gotAuth)
	}
	if gotContentType != "image/png" || len(gotPayloadHash) != 64 || len(gotBody) != len(payload) {
		t.Fatalf("unexpected headers/body: ct=%s hash=%s bodyLen=%d", gotContentType, gotPayloadHash, len(gotBody))
	}
}
