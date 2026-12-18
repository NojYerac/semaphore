package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nojyerac/semaphore/data"
)

// FuzzDecodeJSONBody exercises decodeJSONBody with arbitrary request bodies.
// It must never panic, and a successful decode must leave the response untouched.
func FuzzDecodeJSONBody(f *testing.F) {
	seeds := []string{
		`{}`,
		`{"id":"f1","name":"flag","enabled":true}`,
		`{"strategies":[{"type":"percentage_rollout","payload":{"percentage":42}}]}`,
		`{"strategies":[{"type":"user_targeting","payload":{"user_ids":["u1"]}}]}`,
		`[]`,
		`null`,
		`"just a string"`,
		`42`,
		`{"name":`,
		``,
		`{"name":"a"} trailing garbage`,
		`{"name":"` + strings.Repeat("x", 1024) + `"}`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	routes := &Routes{}
	f.Fuzz(func(t *testing.T, body []byte) {
		req := httptest.NewRequest(http.MethodPost, "/flags", strings.NewReader(string(body)))
		req.Header.Set(contentTypeHeader, mimeApplicationJSON)
		rec := httptest.NewRecorder()

		flag := new(data.FeatureFlag)
		ok := routes.decodeJSONBody(context.Background(), rec, req, flag)

		if ok {
			if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
				t.Fatalf("successful decode wrote a response: code=%d body=%q", rec.Code, rec.Body.String())
			}
		} else if rec.Code != http.StatusBadRequest {
			t.Fatalf("failed decode returned status %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})
}

// FuzzRequireJSONContentType exercises requireJSONContentType with arbitrary
// Content-Type header values. It must accept exactly the values with the
// application/json prefix and reject everything else with 415.
func FuzzRequireJSONContentType(f *testing.F) {
	seeds := []string{
		"application/json",
		"application/json; charset=utf-8",
		"text/plain",
		"",
		"application/jsonx",
		"APPLICATION/JSON",
		"application/xml",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	routes := &Routes{}
	f.Fuzz(func(t *testing.T, ct string) {
		req := httptest.NewRequest(http.MethodPost, "/flags", http.NoBody)
		req.Header.Set(contentTypeHeader, ct)
		rec := httptest.NewRecorder()

		ok := routes.requireJSONContentType(rec, req)
		want := strings.HasPrefix(ct, mimeApplicationJSON)
		if ok != want {
			t.Fatalf("requireJSONContentType(%q) = %v, want %v", ct, ok, want)
		}
		if !ok && rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("rejected content type %q returned status %d, want %d",
				ct, rec.Code, http.StatusUnsupportedMediaType)
		}
	})
}
