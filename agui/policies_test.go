package agui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPoliciesDefaultAndPerThread(t *testing.T) {
	p := NewPolicies("deny")
	if got := p.Policy("t1"); got != "deny" {
		t.Fatalf("default = %q", got)
	}
	if got := p.Set("t1", "auto"); got != "auto" {
		t.Fatalf("set = %q", got)
	}
	if !p.Auto("t1") {
		t.Fatal("t1 must be auto")
	}
	// Another conversation keeps the default: the switch is per thread.
	if p.Auto("t2") {
		t.Fatal("t2 must not inherit t1's policy")
	}
	// An unknown value is the safe one.
	if got := p.Set("t1", "nonsense"); got != "deny" {
		t.Fatalf("unknown policy = %q", got)
	}
	// An empty thread changes the default a new conversation starts from.
	p.Set("", "auto")
	if !p.Auto("brand-new") {
		t.Fatal("the default was not updated")
	}
}

func TestPolicyEndpointReadsAndWrites(t *testing.T) {
	ts := httptest.NewServer(NewServer(Options{Token: "s3cr3t", Permissions: "deny"}, fakeRunner{}).Handler())
	defer ts.Close()

	do := func(method, path, body string) (*http.Response, map[string]string) {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer s3cr3t")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do: %v", err)
		}
		defer resp.Body.Close()
		var doc map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&doc)
		return resp, doc
	}

	resp, doc := do(http.MethodGet, "/control/policy?threadId=t1", "")
	if resp.StatusCode != http.StatusOK || doc["permissions"] != "deny" {
		t.Fatalf("get = %d %v", resp.StatusCode, doc)
	}
	resp, doc = do(http.MethodPost, "/control/policy", `{"threadId":"t1","permissions":"auto"}`)
	if resp.StatusCode != http.StatusOK || doc["permissions"] != "auto" {
		t.Fatalf("post = %d %v", resp.StatusCode, doc)
	}
	_, doc = do(http.MethodGet, "/control/policy?threadId=t1", "")
	if doc["permissions"] != "auto" {
		t.Fatalf("get after post = %v", doc)
	}
	// Another thread is untouched.
	_, doc = do(http.MethodGet, "/control/policy?threadId=t2", "")
	if doc["permissions"] != "deny" {
		t.Fatalf("t2 = %v", doc)
	}

	// The endpoint is behind the same bearer token as the runs.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/control/policy?threadId=t1", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("unauthorized: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}
}
