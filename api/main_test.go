package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Table-driven test: the idiomatic Go testing pattern.
func TestParsePaging(t *testing.T) {
	tests := []struct {
		name               string
		query              string
		wantLimit, wantOff int
		wantErr            bool
	}{
		{"defaults", "", 20, 0, false},
		{"min limit", "limit=1", 1, 0, false},
		{"max limit", "limit=100", 100, 0, false},
		{"limit zero", "limit=0", 0, 0, true},
		{"limit above max", "limit=101", 0, 0, true},
		{"limit not a number", "limit=abc", 0, 0, true},
		{"offset zero", "offset=0", 20, 0, false},
		{"negative offset", "offset=-1", 0, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q, _ := url.ParseQuery(tc.query)
			limit, off, msg := parsePaging(q)
			if (msg != "") != tc.wantErr {
				t.Fatalf("error = %q, wantErr %v", msg, tc.wantErr)
			}
			if !tc.wantErr && (limit != tc.wantLimit || off != tc.wantOff) {
				t.Errorf("got (%d,%d), want (%d,%d)", limit, off, tc.wantLimit, tc.wantOff)
			}
		})
	}
}

func TestDeviceRequiresAuth(t *testing.T) {
	srv := NewRouter(NewStore())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/device", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestLogin(t *testing.T) {
	srv := NewRouter(NewStore())
	cases := map[string]struct {
		body string
		want int
	}{
		"valid":          {`{"email":"qa@acme.com","password":"acme-pass"}`, 200},
		"wrong password": {`{"email":"qa@acme.com","password":"x"}`, 401},
		"malformed json": {`{"email":`, 400},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/user/auth", strings.NewReader(tc.body)))
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
