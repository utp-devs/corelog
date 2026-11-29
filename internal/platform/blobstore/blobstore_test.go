package blobstore_test

import (
	"strings"
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
)

func TestValidateKey(t *testing.T) {
	valid := []string{"a", "attachments/2026/file.pdf", "avatars/0123abcd", strings.Repeat("k", blobstore.MaxKeyLength)}
	for _, k := range valid {
		if err := blobstore.ValidateKey(k); err != nil {
			t.Errorf("ValidateKey(%q) = %v", k, err)
		}
	}
	invalid := []string{"", "/a", "a/", "a//b", "a/../b", "..", ".", ".env", "a\\b", "c:x", "a|b", "tab\tx", strings.Repeat("k", blobstore.MaxKeyLength+1)}
	for _, k := range invalid {
		if err := blobstore.ValidateKey(k); err == nil {
			t.Errorf("ValidateKey(%q) accepted", k)
		}
	}
}

func TestValidateMetadata(t *testing.T) {
	if err := blobstore.ValidateMetadata("image/png", map[string]string{"owner-id": "42"}); err != nil {
		t.Fatalf("valid metadata rejected: %v", err)
	}
	if err := blobstore.ValidateMetadata("image/png\n", nil); err == nil {
		t.Error("content type with newline accepted")
	}
	if err := blobstore.ValidateMetadata("", map[string]string{"Owner": "x"}); err == nil {
		t.Error("uppercase metadata key accepted")
	}
	if err := blobstore.ValidateMetadata("", map[string]string{"k": strings.Repeat("v", 300)}); err == nil {
		t.Error("oversized metadata value accepted")
	}
}

func TestValidatePutDefaultsContentType(t *testing.T) {
	ct, err := blobstore.ValidatePut("a.bin", 0, blobstore.PutOptions{})
	if err != nil || ct != blobstore.DefaultContentType {
		t.Fatalf("ValidatePut = %q, %v", ct, err)
	}
	if _, err := blobstore.ValidatePut("a.bin", -1, blobstore.PutOptions{}); err == nil {
		t.Error("negative size accepted")
	}
}

func TestValidateListAndExpiry(t *testing.T) {
	if blobstore.ValidateList(0) == nil || blobstore.ValidateList(blobstore.MaxListLimit+1) == nil {
		t.Error("list limit bounds not enforced")
	}
	if blobstore.ValidateExpiry(0) == nil || blobstore.ValidateExpiry(blobstore.MaxPresignExpiry+1) == nil {
		t.Error("expiry bounds not enforced")
	}
	if blobstore.ValidateExpiry(blobstore.MaxPresignExpiry) != nil {
		t.Error("seven days rejected")
	}
}
