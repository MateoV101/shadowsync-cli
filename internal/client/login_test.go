package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoginRejectsMalformedCodeBeforeSending(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	id, secret, pin := "0123456789abcdef", "abcdefghijklmnopqrstuvwxyz234567", strings.Repeat("ab", 32)
	for _, code := range []string{
		"ssc_" + id + "_" + secret + "." + pin[:40],
		"ssc_" + id + "_" + secret,
		"ssc_" + id + "_" + secret + "." + strings.ToUpper(pin),
		"ssc_" + id + "_" + secret + "." + strings.Repeat("zz", 32),
		"ssc_" + id[:15] + "_" + secret + "." + pin,
		"ssc_" + id + "_" + secret[:31] + "." + pin,
		"ssc_" + id + "_" + secret + "1." + pin,
	} {
		if _, err := Login(context.Background(), srv.URL, code); !errors.Is(err, ErrMalformedCode) {
			t.Errorf("Login(%q) = %v, want ErrMalformedCode", code, err)
		}
	}

	if _, err := Login(context.Background(), srv.URL, "ssk_0123456789abcdef_"+secret+"."+pin); !errors.Is(err, ErrMalformedCode) {
		t.Errorf("API key accepted: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests sent", n)
	}
}

func TestLoginWrongPinNeverSendsCode(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	code := "ssc_0123456789abcdef_abcdefghijklmnopqrstuvwxyz234567." + strings.Repeat("ab", 32)
	if _, err := Login(context.Background(), srv.URL, code); !errors.Is(err, ErrPinMismatch) {
		t.Fatalf("wrong pin: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("request sent despite a pin mismatch")
	}
}

func TestErrorCodeParsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"enrollment code already used","code":"enroll_code_used"}`))
	}))
	defer srv.Close()
	_, err := testClient(srv, 0).Me(context.Background())
	if CodeOf(err) != CodeEnrollUsed || StatusOf(err) != http.StatusUnauthorized || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("%v (code %q)", err, CodeOf(err))
	}
}
