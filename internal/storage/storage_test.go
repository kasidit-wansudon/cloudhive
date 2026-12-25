package storage

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestLocalStorage(t *testing.T) *LocalStorage {
	t.Helper()
	dir := t.TempDir()
	ls, err := NewLocalStorage(dir)
	if err != nil {
		t.Fatalf("failed to create LocalStorage: %v", err)
	}
	return ls
}

func mustUpload(t *testing.T, ls *LocalStorage, bucket, key string, r io.Reader) {
	t.Helper()
	if _, err := ls.Upload(context.Background(), bucket, key, r, UploadOptions{}); err != nil {
		t.Fatalf("upload %s/%s: %v", bucket, key, err)
	}
}

func TestLocalStorageStaysInsideBucket(t *testing.T) {
	parent := t.TempDir()
	secret := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	ls, err := NewLocalStorage(filepath.Join(parent, "root"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	mustUpload(t, ls, "other", "private.txt", strings.NewReader("other tenant"))
	if err := os.Symlink(secret, filepath.Join(ls.root, "other", "link.txt")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ bucket, key string }{
		{"bucket", "../../secret.txt"},
		{"bucket", "../other/private.txt"},
		{"bucket", secret},
		{"bucket", ""},
		{"..", "secret.txt"},
		{".", "other/private.txt"},
		{"", "other/private.txt"},
		{"other", "link.txt"},
	} {
		if rc, err := ls.Download(ctx, tc.bucket, tc.key); err == nil {
			_ = rc.Close()
			t.Errorf("Download(%q, %q) was allowed", tc.bucket, tc.key)
		}
		if _, err := ls.Upload(ctx, tc.bucket, tc.key, strings.NewReader("x"), UploadOptions{}); err == nil {
			t.Errorf("Upload(%q, %q) was allowed", tc.bucket, tc.key)
		}
		if ok, err := ls.Exists(ctx, tc.bucket, tc.key); ok || err == nil {
			t.Errorf("Exists(%q, %q) = %v, %v; want an error", tc.bucket, tc.key, ok, err)
		}
	}
	for _, key := range []string{"../../secret.txt", "../other/private.txt"} {
		if err := ls.Delete(ctx, "bucket", key); err == nil {
			t.Errorf("Delete(%q) was allowed", key)
		}
	}
	if _, err := ls.List(ctx, "..", ""); err == nil {
		t.Error("List of the parent directory was allowed")
	}
	if got, err := os.ReadFile(secret); err != nil || string(got) != "secret" {
		t.Errorf("file outside the root changed: %q, %v", got, err)
	}
	if ok, err := ls.Exists(ctx, "other", "private.txt"); err != nil || !ok {
		t.Errorf("file of the other bucket is gone: %v, %v", ok, err)
	}
}

func TestLocalStorageUploadAndDownload(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	content := "hello, world!"
	info, err := ls.Upload(ctx, "mybucket", "test.txt", strings.NewReader(content), UploadOptions{ContentType: "text/plain"})
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	if info.Key != "test.txt" {
		t.Errorf("expected key %q, got %q", "test.txt", info.Key)
	}
	if info.Bucket != "mybucket" {
		t.Errorf("expected bucket %q, got %q", "mybucket", info.Bucket)
	}
	if info.Size != int64(len(content)) {
		t.Errorf("expected size %d, got %d", len(content), info.Size)
	}
	if info.ContentType != "text/plain" {
		t.Errorf("expected content type %q, got %q", "text/plain", info.ContentType)
	}

	rc, err := ls.Download(ctx, "mybucket", "test.txt")
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(data) != content {
		t.Errorf("expected %q, got %q", content, string(data))
	}
}

func TestLocalStorageUploadDefaultContentType(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	info, err := ls.Upload(ctx, "bucket", "file.bin", bytes.NewReader([]byte{1, 2, 3}), UploadOptions{})
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	if info.ContentType != "application/octet-stream" {
		t.Errorf("expected default content type %q, got %q", "application/octet-stream", info.ContentType)
	}
}

func TestLocalStorageDelete(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	mustUpload(t, ls, "bucket", "todelete.txt", strings.NewReader("data"))

	err := ls.Delete(ctx, "bucket", "todelete.txt")
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	exists, err := ls.Exists(ctx, "bucket", "todelete.txt")
	if err != nil {
		t.Fatalf("exists check failed: %v", err)
	}
	if exists {
		t.Error("expected file to not exist after delete")
	}
}

func TestLocalStorageDeleteNonexistent(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	// Deleting a nonexistent file should not error
	err := ls.Delete(ctx, "bucket", "nonexistent.txt")
	if err != nil {
		t.Fatalf("expected no error deleting nonexistent file, got: %v", err)
	}
}

func TestLocalStorageExists(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	exists, err := ls.Exists(ctx, "bucket", "missing.txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if exists {
		t.Error("expected file to not exist")
	}

	mustUpload(t, ls, "bucket", "present.txt", strings.NewReader("data"))
	exists, err = ls.Exists(ctx, "bucket", "present.txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !exists {
		t.Error("expected file to exist after upload")
	}
}

func TestLocalStorageList(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	mustUpload(t, ls, "bucket", "docs/a.txt", strings.NewReader("a"))
	mustUpload(t, ls, "bucket", "docs/b.txt", strings.NewReader("b"))
	mustUpload(t, ls, "bucket", "images/c.png", strings.NewReader("c"))

	all, err := ls.List(ctx, "bucket", "")
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if len(all) != 3 {
		t.Errorf("expected 3 files, got %d", len(all))
	}

	docsOnly, err := ls.List(ctx, "bucket", "docs/")
	if err != nil {
		t.Fatalf("list with prefix failed: %v", err)
	}
	if len(docsOnly) != 2 {
		t.Errorf("expected 2 files under docs/, got %d", len(docsOnly))
	}
}

func TestLocalStorageGetSignedURL(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	url, err := ls.GetSignedURL(ctx, "mybucket", "file.txt", 10*time.Minute)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(url, "/files/mybucket/file.txt") {
		t.Errorf("expected URL to contain bucket and key, got %q", url)
	}
	if !strings.Contains(url, "expires=") {
		t.Error("expected URL to contain expires parameter")
	}
	if !strings.Contains(url, "sig=") {
		t.Error("expected URL to contain sig parameter")
	}
}

func TestLocalStorageDownloadNotFound(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	_, err := ls.Download(ctx, "bucket", "missing.txt")
	if err == nil {
		t.Fatal("expected error for downloading nonexistent file, got nil")
	}
}

func TestLocalStorageDirectoryCreation(t *testing.T) {
	ls := newTestLocalStorage(t)
	ctx := context.Background()

	_, err := ls.Upload(ctx, "bucket", "deep/nested/dir/file.txt", strings.NewReader("data"), UploadOptions{})
	if err != nil {
		t.Fatalf("upload to nested path failed: %v", err)
	}

	fullPath := filepath.Join(ls.root, "bucket", "deep", "nested", "dir", "file.txt")
	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		t.Error("expected nested directories to be created")
	}
}

func TestNewStorageFactoryLocal(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStorage(Config{Provider: "local", LocalRoot: dir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s == nil {
		t.Fatal("expected non-nil storage")
	}
}

func TestNewStorageFactoryUnknown(t *testing.T) {
	_, err := NewStorage(Config{Provider: "unknown"})
	if err == nil {
		t.Fatal("expected error for unknown provider, got nil")
	}
}

func TestNewLocalStorageDefaultRoot(t *testing.T) {
	ls, err := NewLocalStorage("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ls.root == "" {
		t.Fatal("expected non-empty root")
	}
	// Cleanup
	os.RemoveAll("/tmp/cloudhive-storage")
}
