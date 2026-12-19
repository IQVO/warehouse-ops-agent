package http

import (
	"bytes"
	"encoding/json"
	"mime"
	nethttp "net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// decodeActOnce runs decodeActBody the way a handler does and returns whether it continued and the status.
func decodeActOnce(t *testing.T, contentType string, body []byte, dst any) (bool, int) {
	t.Helper()
	req := httptest.NewRequest(nethttp.MethodPost, "/act/release-next-work/approvals", bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	ok := decodeActBody(rec, req, dst)
	status := rec.Code
	if ok {
		status = nethttp.StatusOK
	}
	return ok, status
}

// FuzzDecodeActBody: the act routes' body decoder never panics and answers exactly one of continue, 400, 413 or
// 415. It continues only for an application/json media type, one complete JSON value no larger than the
// limit (trailing data, including a stray closing bracket, is refused) and, for an object, only the declared
// field (unknown fields are refused, matched case-insensitively like encoding/json).
func FuzzDecodeActBody(f *testing.F) {
	for _, s := range []string{
		``, `{}`, `{"token":"t"}`, `{"token":"t"}}`, `{"token":"t"} {"token":"u"}`, `{"Token":"t"}`, `{"tokenx":"t"}`,
		`{"token":1}`, `null`, `[]`, `"x"`, `{"token":"t"}]`, `{"token":`, ` {"token":"t"} `, "{\"token\":\"t\"}\f",
	} {
		f.Add("application/json", []byte(s))
	}
	f.Add("application/json; charset=utf-8", []byte(`{"token":"t"}`))
	f.Add("text/plain", []byte(`{"token":"t"}`))
	f.Add("", []byte(`{}`))
	f.Add("application/JSON", []byte(`{}`))
	f.Fuzz(func(t *testing.T, contentType string, body []byte) {
		var dst releaseApproveRequest
		ok, status := decodeActOnce(t, contentType, body, &dst)
		switch status {
		case nethttp.StatusOK, nethttp.StatusBadRequest, nethttp.StatusRequestEntityTooLarge, nethttp.StatusUnsupportedMediaType:
		default:
			t.Fatalf("decodeActBody answered %d for %q %q", status, contentType, body)
		}
		mt, _, err := mime.ParseMediaType(contentType)
		if !ok {
			if status == nethttp.StatusOK || (err == nil && mt == "application/json" && status == nethttp.StatusUnsupportedMediaType) {
				t.Fatalf("refusal with status %d for content type %q", status, contentType)
			}
			return
		}
		if err != nil || mt != "application/json" {
			t.Fatalf("accepted content type %q", contentType)
		}
		assertAcceptedBody(t, body)
	})
}

// assertAcceptedBody: a body the decoder let through is one JSON value within the limit whose object keys are
// all the declared field.
func assertAcceptedBody(t *testing.T, body []byte) {
	t.Helper()
	if len(body) > maxActBodyBytes || !json.Valid(body) {
		t.Fatalf("accepted a body that is oversize or not exactly one JSON value: %q", body)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return
	}
	for k := range obj {
		if !strings.EqualFold(k, "token") {
			t.Fatalf("accepted unknown field %q in %q", k, body)
		}
	}
}

var idempotencyKeyShape = regexp.MustCompile(`^[\x21-\x7e]([\x20-\x7e]{0,126}[\x21-\x7e])?$`)

// FuzzValidIdempotencyKey: the key rule is exactly "1-128 printable ASCII, first and last visible" (the fleet
// REST guideline pattern), checked against an independent regular expression.
func FuzzValidIdempotencyKey(f *testing.F) {
	for _, s := range []string{"", "a", " a", "a ", "a b", "a\tb", "é", strings.Repeat("a", 128), strings.Repeat("a", 129), "a\x7fb", "~", "\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, key string) {
		if got, want := validIdempotencyKey(key), idempotencyKeyShape.MatchString(key); got != want {
			t.Fatalf("validIdempotencyKey(%q) = %v, the guideline pattern says %v", key, got, want)
		}
	})
}

// FuzzReadIdempotencyKey: whatever header values arrive, the act middleware's reader never panics and
// continues only for exactly one valid value, which it returns unchanged; otherwise it answers 400.
func FuzzReadIdempotencyKey(f *testing.F) {
	f.Add("k1", "", uint8(1))
	f.Add("k1", "k2", uint8(2))
	f.Add(" k1", "", uint8(1))
	f.Add("", "", uint8(0))
	f.Fuzz(func(t *testing.T, a, b string, n uint8) {
		req := httptest.NewRequest(nethttp.MethodPost, "/x", nil)
		var values []string
		for i, v := range []string{a, b} {
			if i < int(n%3) {
				values = append(values, v)
			}
		}
		for _, v := range values {
			// the net/http stack never delivers header values with CR, LF or NUL
			if strings.ContainsAny(v, "\r\n\x00") {
				return
			}
			req.Header.Add(idempotencyKeyHeader, v)
		}
		rec := httptest.NewRecorder()
		key, ok := readIdempotencyKey(rec, req)
		stored := req.Header.Values(idempotencyKeyHeader)
		if want := len(stored) == 1 && validIdempotencyKey(stored[0]); ok != want {
			t.Fatalf("headers %q: ok = %v, want %v", stored, ok, want)
		}
		if ok && key != stored[0] {
			t.Fatalf("key %q != header %q", key, stored[0])
		}
		if !ok && rec.Code != nethttp.StatusBadRequest {
			t.Fatalf("refused key answered %d", rec.Code)
		}
	})
}
