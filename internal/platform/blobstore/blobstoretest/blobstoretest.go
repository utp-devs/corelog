// Package blobstoretest is the language-neutral conformance suite for blobstore adapters.
// Run calls a factory that returns a store for each scenario. Scenarios use their own random key
// namespace, so several scenarios can share one bucket.
//
// Scenarios, in the order Run executes them:
//
//  1. PutGetRoundtrip: bytes written come back unchanged; Get reports size and key.
//  2. Overwrite: a second Put replaces the content and the size.
//  3. StatReturnsInfo: Stat reports the size and modification time without reading content.
//  4. MissingObjectIsNotFound: Get and Stat return ErrNotFound for an absent key.
//  5. DeleteIsIdempotent: Delete removes the object; deleting it again is not an error.
//  6. ListPrefix: List returns only keys under the prefix, sorted.
//  7. ListPagination: pages of 3 cover 7 keys exactly once, in order, and the last page has no cursor.
//  8. LargeStream20MB: a 20 MB body is streamed in and out and its SHA-256 matches.
//  9. ContentTypeAndMetadata: content type and metadata come back unchanged.
//
// 10. InvalidKeys: every invalid key returns ErrInvalidKey from every method that takes a key.
// 11. ConcurrentPuts: 16 concurrent writers on one key leave exactly one complete version.
// 12. PresignGetOverHTTP: a presigned GET downloads the object over plain HTTP, when supported.
// 13. PresignPutOverHTTP: a presigned PUT uploads over plain HTTP, when supported.
// 14. IfNotExists: the second Put with IfNotExists returns ErrExists and keeps the first content.
// 15. SizeMismatch: a short or long body fails and leaves no object behind.
// 16. EmptyObject: a zero-byte object round-trips.
// 17. RejectsInvalidArguments: bad metadata, negative sizes, bad list limits and bad expiries fail.
package blobstoretest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhonsferg/corelog/internal/platform/blobstore"
)

// Run executes every scenario, each against a store from factory.
func Run(t *testing.T, factory func(t *testing.T) blobstore.Store) {
	t.Helper()
	scenarios := []struct {
		name string
		fn   func(t *testing.T, s blobstore.Store)
	}{
		{"PutGetRoundtrip", putGetRoundtrip},
		{"Overwrite", overwrite},
		{"StatReturnsInfo", statReturnsInfo},
		{"MissingObjectIsNotFound", missingObjectIsNotFound},
		{"DeleteIsIdempotent", deleteIsIdempotent},
		{"ListPrefix", listPrefix},
		{"ListPagination", listPagination},
		{"LargeStream20MB", largeStream20MB},
		{"ContentTypeAndMetadata", contentTypeAndMetadata},
		{"InvalidKeys", invalidKeys},
		{"ConcurrentPuts", concurrentPuts},
		{"PresignGetOverHTTP", presignGetOverHTTP},
		{"PresignPutOverHTTP", presignPutOverHTTP},
		{"IfNotExists", ifNotExists},
		{"SizeMismatch", sizeMismatch},
		{"EmptyObject", emptyObject},
		{"RejectsInvalidArguments", rejectsInvalidArguments},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			sc.fn(t, factory(t))
		})
	}
}

// namespace returns a fresh key prefix for one scenario.
func namespace(t *testing.T) string {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return "ct-" + hex.EncodeToString(b[:]) + "/"
}

func put(t *testing.T, s blobstore.Store, key string, data []byte, opts blobstore.PutOptions) blobstore.Info {
	t.Helper()
	info, err := s.Put(context.Background(), key, bytes.NewReader(data), int64(len(data)), opts)
	if err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
	return info
}

func read(t *testing.T, s blobstore.Store, key string) ([]byte, blobstore.Info) {
	t.Helper()
	rc, info, err := s.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %q: %v", key, err)
	}
	return data, info
}

func putGetRoundtrip(t *testing.T, s blobstore.Store) {
	ns := namespace(t)
	key := ns + "docs/report.bin"
	data := []byte("hello object store")
	put(t, s, key, data, blobstore.PutOptions{})
	got, info := read(t, s, key)
	if !bytes.Equal(got, data) {
		t.Fatalf("content = %q, want %q", got, data)
	}
	if info.Key != key || info.Size != int64(len(data)) {
		t.Fatalf("info = %+v", info)
	}
}

func overwrite(t *testing.T, s blobstore.Store) {
	key := namespace(t) + "a.txt"
	put(t, s, key, []byte("first version, longer"), blobstore.PutOptions{})
	put(t, s, key, []byte("v2"), blobstore.PutOptions{})
	got, info := read(t, s, key)
	if string(got) != "v2" || info.Size != 2 {
		t.Fatalf("after overwrite: content %q size %d", got, info.Size)
	}
}

func statReturnsInfo(t *testing.T, s blobstore.Store) {
	key := namespace(t) + "stat.bin"
	put(t, s, key, make([]byte, 1234), blobstore.PutOptions{ContentType: "image/png"})
	info, err := s.Stat(context.Background(), key)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 1234 || info.Key != key || info.ModTime.IsZero() {
		t.Fatalf("Stat = %+v", info)
	}
}

func missingObjectIsNotFound(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "missing"
	if _, _, err := s.Get(ctx, key); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("Get missing: %v", err)
	}
	if _, err := s.Stat(ctx, key); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("Stat missing: %v", err)
	}
}

func deleteIsIdempotent(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "gone"
	put(t, s, key, []byte("x"), blobstore.PutOptions{})
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Stat(ctx, key); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("after delete Stat: %v", err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
}

func listPrefix(t *testing.T, s blobstore.Store) {
	ns := namespace(t)
	for _, k := range []string{"a/one", "a/two", "b/three"} {
		put(t, s, ns+k, []byte(k), blobstore.PutOptions{})
	}
	page, err := s.List(context.Background(), ns+"a/", "", 100)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var keys []string
	for _, it := range page.Items {
		keys = append(keys, it.Key)
	}
	want := []string{ns + "a/one", ns + "a/two"}
	if fmt.Sprint(keys) != fmt.Sprint(want) || page.NextCursor != "" {
		t.Fatalf("List = %v (next %q), want %v", keys, page.NextCursor, want)
	}
}

func listPagination(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	ns := namespace(t)
	var want []string
	for i := 0; i < 7; i++ {
		k := fmt.Sprintf("%spage/item-%02d", ns, i)
		put(t, s, k, []byte{byte(i)}, blobstore.PutOptions{})
		want = append(want, k)
	}
	var got []string
	cursor := ""
	pages := 0
	for {
		page, err := s.List(ctx, ns+"page/", cursor, 3)
		if err != nil {
			t.Fatalf("List page %d: %v", pages, err)
		}
		pages++
		for _, it := range page.Items {
			got = append(got, it.Key)
		}
		if page.NextCursor == "" {
			break
		}
		if pages > 10 {
			t.Fatal("pagination does not terminate")
		}
		cursor = page.NextCursor
	}
	if pages != 3 || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pages = %d, keys = %v", pages, got)
	}
}

// patternReader produces n deterministic bytes without allocating them.
type patternReader struct {
	n, pos int64
	rng    *mrand.ChaCha8
}

func (p *patternReader) Read(b []byte) (int, error) {
	if p.pos >= p.n {
		return 0, io.EOF
	}
	if int64(len(b)) > p.n-p.pos {
		b = b[:p.n-p.pos]
	}
	var seed [8]byte
	for i := range b {
		if i%8 == 0 {
			v := p.rng.Uint64()
			for j := range seed {
				seed[j] = byte(v >> (8 * j))
			}
		}
		b[i] = seed[i%8]
	}
	p.pos += int64(len(b))
	return len(b), nil
}

func largeStream20MB(t *testing.T, s blobstore.Store) {
	const size = 20 << 20
	key := namespace(t) + "large.bin"
	var seed [32]byte
	src := &patternReader{n: size, rng: mrand.NewChaCha8(seed)}
	h1 := sha256.New()
	info, err := s.Put(context.Background(), key, io.TeeReader(src, h1), size, blobstore.PutOptions{ContentType: "application/octet-stream"})
	if err != nil {
		t.Fatalf("Put 20 MB: %v", err)
	}
	if info.Size != size {
		t.Fatalf("size = %d", info.Size)
	}
	rc, _, err := s.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer func() { _ = rc.Close() }()
	h2 := sha256.New()
	n, err := io.Copy(h2, rc)
	if err != nil {
		t.Fatalf("stream out: %v", err)
	}
	if n != size || hex.EncodeToString(h1.Sum(nil)) != hex.EncodeToString(h2.Sum(nil)) {
		t.Fatalf("20 MB mismatch: read %d bytes", n)
	}
}

func contentTypeAndMetadata(t *testing.T, s blobstore.Store) {
	key := namespace(t) + "meta.pdf"
	meta := map[string]string{"owner-id": "42", "kind": "attachment"}
	put(t, s, key, []byte("%PDF"), blobstore.PutOptions{ContentType: "application/pdf", Metadata: meta})
	_, info := read(t, s, key)
	if info.ContentType != "application/pdf" {
		t.Fatalf("Get content type = %q", info.ContentType)
	}
	for k, v := range meta {
		if info.Metadata[k] != v {
			t.Fatalf("Get metadata = %v, want %v", info.Metadata, meta)
		}
	}
	st, err := s.Stat(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if st.ContentType != "application/pdf" || st.Metadata["owner-id"] != "42" || st.Metadata["kind"] != "attachment" {
		t.Fatalf("Stat = %+v", st)
	}
}

func invalidKeys(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	bad := []string{
		"", "/abs", "a//b", "a/", "../escape", "a/../b", "./x", ".hidden", "a/.env",
		"back\\slash", "colon:name", "star*", "ctl\x01", strings.Repeat("k", blobstore.MaxKeyLength+1),
	}
	for _, k := range bad {
		if _, err := s.Put(ctx, k, bytes.NewReader(nil), 0, blobstore.PutOptions{}); !errors.Is(err, blobstore.ErrInvalidKey) {
			t.Errorf("Put(%q) = %v, want ErrInvalidKey", k, err)
		}
		if _, _, err := s.Get(ctx, k); !errors.Is(err, blobstore.ErrInvalidKey) {
			t.Errorf("Get(%q) = %v, want ErrInvalidKey", k, err)
		}
		if _, err := s.Stat(ctx, k); !errors.Is(err, blobstore.ErrInvalidKey) {
			t.Errorf("Stat(%q) = %v, want ErrInvalidKey", k, err)
		}
		if err := s.Delete(ctx, k); !errors.Is(err, blobstore.ErrInvalidKey) {
			t.Errorf("Delete(%q) = %v, want ErrInvalidKey", k, err)
		}
	}
}

func concurrentPuts(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "race.bin"
	const writers = 16
	const size = 256 << 10
	contents := make([][]byte, writers)
	for i := range contents {
		contents[i] = bytes.Repeat([]byte{byte('A' + i)}, size)
	}
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Put(ctx, key, bytes.NewReader(contents[i]), size, blobstore.PutOptions{})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Put: %v", err)
		}
	}
	got, info := read(t, s, key)
	if info.Size != size || len(got) != size {
		t.Fatalf("size after race = %d, read %d", info.Size, len(got))
	}
	for _, c := range contents {
		if bytes.Equal(got, c) {
			return
		}
	}
	t.Fatal("object is a mix of writes, not one complete version")
}

func presignGetOverHTTP(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "shared.txt"
	data := []byte("presigned download")
	put(t, s, key, data, blobstore.PutOptions{})
	u, err := s.PresignGet(ctx, key, time.Minute)
	if errors.Is(err, blobstore.ErrPresignUnsupported) {
		t.Logf("adapter does not presign: %v", err)
		return
	}
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	resp, err := http.Get(u)
	if err != nil {
		t.Fatalf("GET presigned: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, data) {
		t.Fatalf("presigned GET = %d %q", resp.StatusCode, body)
	}
}

func presignPutOverHTTP(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "uploaded.txt"
	u, err := s.PresignPut(ctx, key, time.Minute)
	if errors.Is(err, blobstore.ErrPresignUnsupported) {
		t.Logf("adapter does not presign: %v", err)
		return
	}
	if err != nil {
		t.Fatalf("PresignPut: %v", err)
	}
	data := []byte("uploaded through a presigned URL")
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT presigned: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("presigned PUT status %d", resp.StatusCode)
	}
	got, _ := read(t, s, key)
	if !bytes.Equal(got, data) {
		t.Fatalf("object after presigned PUT = %q", got)
	}
}

func ifNotExists(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "once.txt"
	put(t, s, key, []byte("first"), blobstore.PutOptions{IfNotExists: true})
	_, err := s.Put(ctx, key, strings.NewReader("second"), 6, blobstore.PutOptions{IfNotExists: true})
	if !errors.Is(err, blobstore.ErrExists) {
		t.Fatalf("second IfNotExists Put = %v, want ErrExists", err)
	}
	if got, _ := read(t, s, key); string(got) != "first" {
		t.Fatalf("content after refused write = %q", got)
	}
}

func sizeMismatch(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	ns := namespace(t)
	short := ns + "short.bin"
	if _, err := s.Put(ctx, short, strings.NewReader("abc"), 10, blobstore.PutOptions{}); err == nil {
		t.Fatal("short body accepted")
	}
	if _, err := s.Stat(ctx, short); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("short body left an object: %v", err)
	}
	long := ns + "long.bin"
	if _, err := s.Put(ctx, long, strings.NewReader("abcdef"), 3, blobstore.PutOptions{}); !errors.Is(err, blobstore.ErrSizeMismatch) {
		t.Fatalf("long body = %v, want ErrSizeMismatch", err)
	}
	if _, err := s.Stat(ctx, long); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("long body left an object: %v", err)
	}
}

func emptyObject(t *testing.T, s blobstore.Store) {
	key := namespace(t) + "empty"
	put(t, s, key, nil, blobstore.PutOptions{})
	got, info := read(t, s, key)
	if len(got) != 0 || info.Size != 0 {
		t.Fatalf("empty object: %d bytes, size %d", len(got), info.Size)
	}
}

func rejectsInvalidArguments(t *testing.T, s blobstore.Store) {
	ctx := context.Background()
	key := namespace(t) + "args"
	if _, err := s.Put(ctx, key, strings.NewReader(""), -1, blobstore.PutOptions{}); !errors.Is(err, blobstore.ErrInvalidArgument) {
		t.Errorf("negative size = %v", err)
	}
	if _, err := s.Put(ctx, key, strings.NewReader(""), 0, blobstore.PutOptions{Metadata: map[string]string{"Bad_Key": "x"}}); !errors.Is(err, blobstore.ErrInvalidMetadata) {
		t.Errorf("bad metadata key = %v", err)
	}
	if _, err := s.Put(ctx, key, strings.NewReader(""), 0, blobstore.PutOptions{Metadata: map[string]string{"ok": "tab\there"}}); !errors.Is(err, blobstore.ErrInvalidMetadata) {
		t.Errorf("bad metadata value = %v", err)
	}
	if _, err := s.List(ctx, "", "", 0); !errors.Is(err, blobstore.ErrInvalidArgument) {
		t.Errorf("list limit 0 = %v", err)
	}
	if _, err := s.List(ctx, "", "", blobstore.MaxListLimit+1); !errors.Is(err, blobstore.ErrInvalidArgument) {
		t.Errorf("list limit too large = %v", err)
	}
	if _, err := s.PresignGet(ctx, key, 0); err == nil {
		t.Errorf("zero expiry accepted")
	}
	if _, err := s.PresignPut(ctx, key, blobstore.MaxPresignExpiry+time.Second); err == nil {
		t.Errorf("expiry above 7 days accepted")
	}
}
