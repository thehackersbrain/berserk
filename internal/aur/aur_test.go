package aur

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query()["arg[]"]; len(got) != 2 {
			t.Errorf("asked for %v, want 2 names", got)
		}
		w.Write([]byte(`{"results":[{"Name":"foo","Version":"1-1","Maintainer":null,"NumVotes":3,"OutOfDate":null}]}`)) //nolint:errcheck
	}))
	defer srv.Close()
	old := RPC
	RPC = srv.URL
	defer func() { RPC = old }()

	got, err := Lookup([]string{"foo", "nope"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["foo"].Version != "1-1" || got["foo"].Maintainer != "" || got["foo"].Votes != 3 {
		t.Errorf("unexpected result: %+v", got)
	}
}

func TestLookupServerError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	old := RPC
	RPC = srv.URL
	defer func() { RPC = old }()
	if _, err := Lookup([]string{"foo"}); err == nil {
		t.Error("an HTTP error must not look like \"not in the AUR\"")
	}
}
