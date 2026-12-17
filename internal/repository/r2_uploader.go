package repository

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// CloudflareR2Uploader uploads generated NPC avatar assets directly to Cloudflare R2
// using pure-Go AWS Signature Version 4 S3-compatible PutObject requests.
type CloudflareR2Uploader struct {
	accountID       string
	accessKeyID     string
	secretAccessKey string
	bucket          string
	publicURL       string
	endpointHost    string
	httpClient      *http.Client
}

func NewCloudflareR2Uploader(accountID, accessKeyID, secretAccessKey, bucket, publicURL string) *CloudflareR2Uploader {
	cleanBucket := strings.TrimSpace(bucket)
	if cleanBucket == "" {
		cleanBucket = "azurlane-assets"
	}
	cleanPublic := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if cleanPublic == "" {
		cleanPublic = "https://cdn.azurlane.uk"
	}
	return &CloudflareR2Uploader{
		accountID:       strings.TrimSpace(accountID),
		accessKeyID:     strings.TrimSpace(accessKeyID),
		secretAccessKey: strings.TrimSpace(secretAccessKey),
		bucket:          cleanBucket,
		publicURL:       cleanPublic,
		endpointHost:    fmt.Sprintf("%s.r2.cloudflarestorage.com", strings.TrimSpace(accountID)),
		httpClient:      &http.Client{Timeout: 30 * time.Second},
	}
}

// SetEndpointForTest overrides the S3 endpoint URL (e.g. httptest server) for unit testing.
func (u *CloudflareR2Uploader) SetEndpointForTest(rawURL string) {
	parsed, err := url.Parse(rawURL)
	if err == nil && parsed.Host != "" {
		u.endpointHost = parsed.Host
	}
}

func (u *CloudflareR2Uploader) Configured() bool {
	return u.accountID != "" && u.accessKeyID != "" && u.secretAccessKey != "" && u.bucket != ""
}

func (u *CloudflareR2Uploader) PutObject(ctx context.Context, objectKey, contentType string, body []byte) (string, error) {
	if !u.Configured() {
		return "", fmt.Errorf("cloudflare R2 credentials are not configured")
	}
	cleanKey := strings.TrimLeft(strings.TrimSpace(objectKey), "/")
	if cleanKey == "" {
		return "", fmt.Errorf("empty object key")
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "image/png"
	}

	scheme := "https"
	if strings.HasPrefix(u.endpointHost, "127.0.0.1") || strings.HasPrefix(u.endpointHost, "localhost") {
		scheme = "http"
	}

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	region := "auto"
	service := "s3"
	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)

	encodedKey := encodeS3Path(cleanKey)
	canonicalURI := fmt.Sprintf("/%s/%s", u.bucket, encodedKey)

	payloadSum := sha256.Sum256(body)
	payloadHash := hex.EncodeToString(payloadSum[:])

	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n",
		contentType, u.endpointHost, payloadHash, amzDate)
	signedHeaders := "content-type;host;x-amz-content-sha256;x-amz-date"

	canonicalRequest := strings.Join([]string{
		http.MethodPut,
		canonicalURI,
		"",
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	reqHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		hex.EncodeToString(reqHash[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+u.secretAccessKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		u.accessKeyID, credentialScope, signedHeaders, signature,
	)

	targetURL := fmt.Sprintf("%s://%s%s", scheme, u.endpointHost, canonicalURI)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Host", u.endpointHost)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("Authorization", authHeader)

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("r2 put object: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("r2 put object status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	return fmt.Sprintf("%s/%s", u.publicURL, cleanKey), nil
}

func encodeS3Path(key string) string {
	parts := strings.Split(key, "/")
	for i, part := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(part), "+", "%20")
	}
	return strings.Join(parts, "/")
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
