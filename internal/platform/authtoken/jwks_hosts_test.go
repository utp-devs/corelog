package authtoken

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// dialerTo sends every connection to target and records the address the client asked for.
func dialerTo(target string, asked *[]string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		*asked = append(*asked, addr)
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
}

func TestJWKSPlainHTTPAllowedHost(t *testing.T) {
	keyA := newP256Key(t)
	body := jwksBodyFor(t, map[string]*ecdsa.PublicKey{"kid-a": &keyA.PublicKey})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	// The host name is a container name: it is resolved to the test server by the dialer only.
	jwks, err := NewJWKSKeys("http://Corelog-Service-Auth:8080/.well-known/jwks.json", "corelog-service-auth")
	if err != nil {
		t.Fatalf("allowed host over http refused: %v", err)
	}
	var asked []string
	jwks.client.Transport = &http.Transport{DialContext: dialerTo(srv.Listener.Addr().String(), &asked)}

	if _, err := jwks.Key(context.Background(), "kid-a"); err != nil {
		t.Fatalf("key from allowed host: %v", err)
	}
	if len(asked) != 1 || !strings.EqualFold(asked[0], "corelog-service-auth:8080") {
		t.Fatalf("unexpected dial targets: %v", asked)
	}
}

func TestJWKSPlainHTTPHostOutsideListIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		url   string
		hosts []string
	}{
		{"host not in the list", "http://other-service:8080/jwks", []string{"corelog-service-auth"}},
		{"empty list keeps the old rule", "http://corelog-service-auth:8080/jwks", nil},
		{"suffix of an allowed name", "http://evil-corelog-service-auth:8080/jwks", []string{"corelog-service-auth"}},
		{"user information on an allowed host", "http://u:p@corelog-service-auth:8080/jwks", []string{"corelog-service-auth"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewJWKSKeys(tc.url, tc.hosts...); err == nil {
				t.Fatalf("%s accepted", tc.url)
			}
		})
	}
}

func TestJWKSPlainHTTPRedirectIsNotFollowed(t *testing.T) {
	// The allowed host answers with a redirect to another host name.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil-host:8080/jwks", http.StatusFound)
	}))
	defer srv.Close()

	jwks, err := NewJWKSKeys("http://corelog-service-auth:8080/jwks", "corelog-service-auth")
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	jwks.client.Transport = &http.Transport{DialContext: dialerTo(srv.Listener.Addr().String(), &asked)}

	_, err = jwks.Key(context.Background(), "kid-a")
	if !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("err = %v, want ErrKeyNotFound", err)
	}
	for _, a := range asked {
		if a != "corelog-service-auth:8080" {
			t.Fatalf("redirect followed to %q", a)
		}
	}
}

func TestJWKSPlainHTTPUnreachableAllowedHostDoesNotBlockForever(t *testing.T) {
	jwks, err := NewJWKSKeys("http://corelog-service-auth:8080/jwks", "corelog-service-auth")
	if err != nil {
		t.Fatal(err)
	}
	jwks.waitBudget = 50 * time.Millisecond
	jwks.client.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no route")
	}}
	start := time.Now()
	if _, err := jwks.Key(context.Background(), "kid-a"); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("err = %v, want ErrKeyNotFound", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("lookup blocked for %v", time.Since(start))
	}
}

func TestParsePlainHTTPHosts(t *testing.T) {
	got, err := ParsePlainHTTPHosts(" Corelog-Service-Auth , auth-2 ,corelog-service-auth")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"corelog-service-auth", "auth-2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts = %v, want %v", got, want)
	}
	if got, err := ParsePlainHTTPHosts("  "); err != nil || got != nil {
		t.Fatalf("empty value = %v, %v; want nil", got, err)
	}
	for _, bad := range []string{"*.corelog", "10.0.0.0/8", "host:8080", "a,,b", "user@host", "http://host", "a b", "a..b"} {
		if _, err := ParsePlainHTTPHosts(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
