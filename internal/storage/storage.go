// Package storage provides a file storage abstraction for CloudHive. It defines
// a Storage interface with implementations for local filesystem, AWS S3, and
// Google Cloud Storage. A factory function selects the appropriate backend based
// on configuration.
package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileInfo describes a stored object.
type FileInfo struct {
	Key          string    `json:"key"`
	Bucket       string    `json:"bucket"`
	Size         int64     `json:"size"`
	ContentType  string    `json:"content_type"`
	ETag         string    `json:"etag"`
	LastModified time.Time `json:"last_modified"`
}

// UploadOptions configures an upload operation.
type UploadOptions struct {
	ContentType        string            `json:"content_type"`
	CacheControl       string            `json:"cache_control"`
	ContentDisposition string            `json:"content_disposition"`
	Metadata           map[string]string `json:"metadata"`
	ACL                string            `json:"acl"`
}

// Storage is the interface that all storage backends must implement.
type Storage interface {
	Upload(ctx context.Context, bucket, key string, reader io.Reader, opts UploadOptions) (*FileInfo, error)
	Download(ctx context.Context, bucket, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, bucket, key string) error
	List(ctx context.Context, bucket, prefix string) ([]FileInfo, error)
	GetSignedURL(ctx context.Context, bucket, key string, ttl time.Duration) (string, error)
	Exists(ctx context.Context, bucket, key string) (bool, error)
}

// Config holds provider-specific storage configuration.
type Config struct {
	Provider  string `json:"provider" yaml:"provider"`   // "local", "s3", "gcs"
	LocalRoot string `json:"local_root" yaml:"local_root"` // for local provider
	Region    string `json:"region" yaml:"region"`
	Endpoint  string `json:"endpoint" yaml:"endpoint"`
	AccessKey string `json:"access_key" yaml:"access_key"`
	SecretKey string `json:"secret_key" yaml:"secret_key"`
	ProjectID string `json:"project_id" yaml:"project_id"` // for GCS
	BaseURL   string `json:"base_url" yaml:"base_url"`
}

// NewStorage creates a Storage implementation based on the provider in the config.
func NewStorage(cfg Config) (Storage, error) {
	switch strings.ToLower(cfg.Provider) {
	case "local", "filesystem", "fs":
		return NewLocalStorage(cfg.LocalRoot)
	case "s3", "aws":
		return NewS3Storage(cfg)
	case "gcs", "google":
		return NewGCSStorage(cfg)
	default:
		return nil, fmt.Errorf("storage: unknown provider %q", cfg.Provider)
	}
}

// ==================== Local Storage ====================

// LocalStorage stores files on the local filesystem. All file access goes
// through os.Root, so a bucket or key with ".." cannot leave the directory.
type LocalStorage struct {
	root string
	dir  *os.Root
}

// NewLocalStorage creates a LocalStorage rooted at the given directory.
func NewLocalStorage(root string) (*LocalStorage, error) {
	if root == "" {
		root = "/tmp/cloudhive-storage"
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("storage/local: resolve root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("storage/local: create root dir: %w", err)
	}
	dir, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("storage/local: open root dir: %w", err)
	}
	return &LocalStorage{root: abs, dir: dir}, nil
}

// path returns the file for a key relative to the root. A key may contain
// folders but must stay inside its bucket.
func (l *LocalStorage) path(bucket, key string) (string, error) {
	b, k := filepath.FromSlash(bucket), filepath.FromSlash(key)
	if !filepath.IsLocal(b) || filepath.Clean(b) != filepath.Base(b) || filepath.Clean(b) == "." {
		return "", fmt.Errorf("storage/local: invalid bucket %q", bucket)
	}
	if !filepath.IsLocal(k) || filepath.Clean(k) == "." {
		return "", fmt.Errorf("storage/local: invalid key %q", key)
	}
	return filepath.Join(b, k), nil
}

func (l *LocalStorage) Upload(_ context.Context, bucket, key string, reader io.Reader, opts UploadOptions) (*FileInfo, error) {
	p, err := l.path(bucket, key)
	if err != nil {
		return nil, err
	}
	if err := l.dir.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return nil, fmt.Errorf("storage/local: create dirs: %w", err)
	}

	f, err := l.dir.Create(p)
	if err != nil {
		return nil, fmt.Errorf("storage/local: create file: %w", err)
	}
	defer f.Close()

	written, err := io.Copy(f, reader)
	if err != nil {
		return nil, fmt.Errorf("storage/local: write: %w", err)
	}

	contentType := opts.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return &FileInfo{
		Key:          key,
		Bucket:       bucket,
		Size:         written,
		ContentType:  contentType,
		ETag:         fmt.Sprintf("%x", written),
		LastModified: time.Now(),
	}, nil
}

func (l *LocalStorage) Download(_ context.Context, bucket, key string) (io.ReadCloser, error) {
	p, err := l.path(bucket, key)
	if err != nil {
		return nil, err
	}
	f, err := l.dir.Open(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("storage/local: file not found: %s/%s", bucket, key)
		}
		return nil, fmt.Errorf("storage/local: open: %w", err)
	}
	return f, nil
}

func (l *LocalStorage) Delete(_ context.Context, bucket, key string) error {
	p, err := l.path(bucket, key)
	if err != nil {
		return err
	}
	if err := l.dir.Remove(p); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("storage/local: delete: %w", err)
	}
	return nil
}

func (l *LocalStorage) List(_ context.Context, bucket, prefix string) ([]FileInfo, error) {
	if _, err := l.path(bucket, "any"); err != nil {
		return nil, err
	}
	dir := filepath.Join(l.root, bucket)
	var results []FileInfo

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip unreadable paths
		}
		if info.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		// Normalize to forward slashes.
		rel = filepath.ToSlash(rel)

		if prefix != "" && !strings.HasPrefix(rel, prefix) {
			return nil
		}

		ct := "application/octet-stream"
		switch strings.ToLower(filepath.Ext(rel)) {
		case ".json":
			ct = "application/json"
		case ".html":
			ct = "text/html"
		case ".css":
			ct = "text/css"
		case ".js":
			ct = "application/javascript"
		case ".png":
			ct = "image/png"
		case ".jpg", ".jpeg":
			ct = "image/jpeg"
		case ".pdf":
			ct = "application/pdf"
		}

		results = append(results, FileInfo{
			Key:          rel,
			Bucket:       bucket,
			Size:         info.Size(),
			ContentType:  ct,
			ETag:         fmt.Sprintf("%x-%x", info.Size(), info.ModTime().Unix()),
			LastModified: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("storage/local: walk: %w", err)
	}

	sort.Slice(results, func(i, j int) bool { return results[i].Key < results[j].Key })
	return results, nil
}

func (l *LocalStorage) GetSignedURL(_ context.Context, bucket, key string, ttl time.Duration) (string, error) {
	// Local storage produces a simple self-signed URL for development use.
	expires := time.Now().Add(ttl).Unix()
	sig := signLocal(bucket, key, expires)
	return fmt.Sprintf("/files/%s/%s?expires=%d&sig=%s", bucket, key, expires, sig), nil
}

func (l *LocalStorage) Exists(_ context.Context, bucket, key string) (bool, error) {
	p, err := l.path(bucket, key)
	if err != nil {
		return false, err
	}
	_, err = l.dir.Stat(p)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, fmt.Errorf("storage/local: stat: %w", err)
}

func signLocal(bucket, key string, expires int64) string {
	mac := hmac.New(sha256.New, []byte("cloudhive-dev-secret"))
	_, _ = fmt.Fprintf(mac, "%s/%s/%d", bucket, key, expires)
	return hex.EncodeToString(mac.Sum(nil))[:16]
}

// ==================== S3 Storage ====================

// S3Storage stores files in AWS S3 or compatible services (MinIO, etc.).
type S3Storage struct {
	region    string
	endpoint  string
	accessKey string
	secretKey string
	baseURL   string
	client    *http.Client
}

// NewS3Storage creates an S3Storage from the provided config.
func NewS3Storage(cfg Config) (*S3Storage, error) {
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("storage/s3: access_key and secret_key are required")
	}
	region := cfg.Region
	if region == "" {
		region = "us-east-1"
	}
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = fmt.Sprintf("https://s3.%s.amazonaws.com", region)
	}
	return &S3Storage{
		region:    region,
		endpoint:  endpoint,
		accessKey: cfg.AccessKey,
		secretKey: cfg.SecretKey,
		baseURL:   cfg.BaseURL,
		client:    &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (s *S3Storage) bucketURL(bucket string) string {
	return fmt.Sprintf("%s/%s", strings.TrimRight(s.endpoint, "/"), bucket)
}

func (s *S3Storage) Upload(ctx context.Context, bucket, key string, reader io.Reader, opts UploadOptions) (*FileInfo, error) {
	url := fmt.Sprintf("%s/%s", s.bucketURL(bucket), key)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, reader)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: create upload request: %w", err)
	}

	ct := opts.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	req.Header.Set("Content-Type", ct)
	s.signRequest(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: upload: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("storage/s3: upload returned %d: %s", resp.StatusCode, body)
	}

	return &FileInfo{
		Key:          key,
		Bucket:       bucket,
		ContentType:  ct,
		ETag:         resp.Header.Get("ETag"),
		LastModified: time.Now(),
	}, nil
}

func (s *S3Storage) Download(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	url := fmt.Sprintf("%s/%s", s.bucketURL(bucket), key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: create download request: %w", err)
	}
	s.signRequest(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: download: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("storage/s3: object not found: %s/%s", bucket, key)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, fmt.Errorf("storage/s3: download returned %d: %s", resp.StatusCode, body)
	}
	return resp.Body, nil
}

func (s *S3Storage) Delete(ctx context.Context, bucket, key string) error {
	url := fmt.Sprintf("%s/%s", s.bucketURL(bucket), key)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return fmt.Errorf("storage/s3: create delete request: %w", err)
	}
	s.signRequest(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("storage/s3: delete: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("storage/s3: delete returned %d: %s", resp.StatusCode, body)
	}
	return nil
}

func (s *S3Storage) List(ctx context.Context, bucket, prefix string) ([]FileInfo, error) {
	url := fmt.Sprintf("%s?list-type=2&prefix=%s", s.bucketURL(bucket), prefix)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: create list request: %w", err)
	}
	s.signRequest(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage/s3: list: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("storage/s3: list returned %d: %s", resp.StatusCode, body)
	}

	// A real implementation would parse the XML response. For now, return empty.
	return []FileInfo{}, nil
}

func (s *S3Storage) GetSignedURL(_ context.Context, bucket, key string, ttl time.Duration) (string, error) {
	expires := time.Now().Add(ttl).Unix()
	stringToSign := fmt.Sprintf("GET\n\n\n%d\n/%s/%s", expires, bucket, key)

	mac := hmac.New(sha256.New, []byte(s.secretKey))
	_, _ = mac.Write([]byte(stringToSign))
	sig := hex.EncodeToString(mac.Sum(nil))

	return fmt.Sprintf("%s/%s?AWSAccessKeyId=%s&Expires=%d&Signature=%s",
		s.bucketURL(bucket), key, s.accessKey, expires, sig), nil
}

func (s *S3Storage) Exists(ctx context.Context, bucket, key string) (bool, error) {
	url := fmt.Sprintf("%s/%s", s.bucketURL(bucket), key)
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return false, fmt.Errorf("storage/s3: create head request: %w", err)
	}
	s.signRequest(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("storage/s3: head: %w", err)
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK, nil
}

// signRequest applies a simplified HMAC signature to the request. A production
// implementation would use AWS Signature Version 4.
func (s *S3Storage) signRequest(req *http.Request) {
	now := time.Now().UTC().Format("20060102T150405Z")
	req.Header.Set("x-amz-date", now)
	mac := hmac.New(sha256.New, []byte(s.secretKey))
	_, _ = mac.Write([]byte(req.Method + "\n" + req.URL.Path + "\n" + now))
	sig := hex.EncodeToString(mac.Sum(nil))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s/%s/s3/aws4_request, Signature=%s",
		s.accessKey, time.Now().UTC().Format("20060102"), s.region, sig))
}

// ==================== GCS Storage ====================

// GCSStorage stores files in Google Cloud Storage.
type GCSStorage struct {
	projectID string
	baseURL   string
	client    *http.Client
}

// NewGCSStorage creates a GCSStorage from the provided config.
func NewGCSStorage(cfg Config) (*GCSStorage, error) {
	if cfg.ProjectID == "" {
		return nil, fmt.Errorf("storage/gcs: project_id is required")
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://storage.googleapis.com"
	}
	return &GCSStorage{
		projectID: cfg.ProjectID,
		baseURL:   baseURL,
		client:    &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (g *GCSStorage) objectURL(bucket, key string) string {
	return fmt.Sprintf("%s/storage/v1/b/%s/o/%s", g.baseURL, bucket, key)
}

func (g *GCSStorage) uploadURL(bucket string) string {
	return fmt.Sprintf("%s/upload/storage/v1/b/%s/o?uploadType=media", g.baseURL, bucket)
}

func (g *GCSStorage) Upload(ctx context.Context, bucket, key string, reader io.Reader, opts UploadOptions) (*FileInfo, error) {
	url := g.uploadURL(bucket) + "&name=" + key
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, reader)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: create upload request: %w", err)
	}

	ct := opts.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	req.Header.Set("Content-Type", ct)

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: upload: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("storage/gcs: upload returned %d: %s", resp.StatusCode, body)
	}

	return &FileInfo{
		Key:          key,
		Bucket:       bucket,
		ContentType:  ct,
		LastModified: time.Now(),
	}, nil
}

func (g *GCSStorage) Download(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	url := g.objectURL(bucket, key) + "?alt=media"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: create download request: %w", err)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: download: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("storage/gcs: object not found: %s/%s", bucket, key)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, fmt.Errorf("storage/gcs: download returned %d: %s", resp.StatusCode, body)
	}
	return resp.Body, nil
}

func (g *GCSStorage) Delete(ctx context.Context, bucket, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, g.objectURL(bucket, key), nil)
	if err != nil {
		return fmt.Errorf("storage/gcs: create delete request: %w", err)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("storage/gcs: delete: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("storage/gcs: delete returned %d: %s", resp.StatusCode, body)
	}
	return nil
}

func (g *GCSStorage) List(ctx context.Context, bucket, prefix string) ([]FileInfo, error) {
	url := fmt.Sprintf("%s/storage/v1/b/%s/o?prefix=%s", g.baseURL, bucket, prefix)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: create list request: %w", err)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("storage/gcs: list: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("storage/gcs: list returned %d: %s", resp.StatusCode, body)
	}

	// A full implementation would parse the JSON response. Return empty for now.
	return []FileInfo{}, nil
}

func (g *GCSStorage) GetSignedURL(_ context.Context, bucket, key string, ttl time.Duration) (string, error) {
	expires := time.Now().Add(ttl).Unix()
	return fmt.Sprintf("%s/storage/v1/b/%s/o/%s?expires=%d", g.baseURL, bucket, key, expires), nil
}

func (g *GCSStorage) Exists(ctx context.Context, bucket, key string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.objectURL(bucket, key), nil)
	if err != nil {
		return false, fmt.Errorf("storage/gcs: create metadata request: %w", err)
	}

	resp, err := g.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("storage/gcs: metadata: %w", err)
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK, nil
}
