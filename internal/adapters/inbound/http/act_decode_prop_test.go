package http

import (
	"bytes"
	"encoding/json"
	nethttp "net/http"
	"net/http/httptest"
	"testing"

	"pgregory.net/rapid"
)

// TestActBodyRoundTripAndTrailingDataProp: any token string survives the act body decoder, and the same body
// followed by anything but whitespace (a second value, a stray closing bracket or brace, garbage) is a 400.
func TestActBodyRoundTripAndTrailingDataProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		token := rapid.String().Draw(t, "token")
		raw, err := json.Marshal(releaseApproveRequest{Token: token})
		if err != nil {
			t.Fatal(err)
		}
		decode := func(body []byte) (releaseApproveRequest, int) {
			var dst releaseApproveRequest
			ok, status := decodeActOnceRapid(t, "application/json", body, &dst)
			if ok != (status == nethttp.StatusOK) {
				t.Fatalf("ok = %v with status %d", ok, status)
			}
			return dst, status
		}
		got, status := decode(raw)
		if status != nethttp.StatusOK || got.Token != token {
			t.Fatalf("body %s decoded to %+v with status %d", raw, got, status)
		}
		tail := rapid.SampledFrom([]string{"}", "]", ")", " {}", "{\"token\":\"x\"}", "x", "0", "null", "\x00"}).Draw(t, "tail")
		if _, status := decode(append(append([]byte{}, raw...), tail...)); status != nethttp.StatusBadRequest {
			t.Fatalf("body %s followed by %q answered %d, want 400", raw, tail, status)
		}
		ws := rapid.SampledFrom([]string{" ", "\n", "\t", "\r\n"}).Draw(t, "ws")
		if got, status := decode([]byte(ws + string(raw) + ws)); status != nethttp.StatusOK || got.Token != token {
			t.Fatalf("whitespace around the body changed the outcome: %+v %d", got, status)
		}
	})
}

func decodeActOnceRapid(t *rapid.T, contentType string, body []byte, dst any) (bool, int) {
	req := httptest.NewRequest(nethttp.MethodPost, "/act/release-next-work/approvals", bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	ok := decodeActBody(rec, req, dst)
	if ok {
		return true, nethttp.StatusOK
	}
	return false, rec.Code
}

// TestFingerprintSeparatesRequestsProp: the idempotency fingerprint is deterministic and two requests share it
// exactly when method, path and body all match.
func TestFingerprintSeparatesRequestsProp(t *testing.T) {
	methods := []string{nethttp.MethodPost, nethttp.MethodPut}
	paths := []string{"/a", "/b", "/a%2Fb", "/a/b"}
	bodies := []string{"", "{}", `{"token":"t"}`}
	rapid.Check(t, func(t *rapid.T) {
		m1, m2 := rapid.SampledFrom(methods).Draw(t, "m1"), rapid.SampledFrom(methods).Draw(t, "m2")
		p1, p2 := rapid.SampledFrom(paths).Draw(t, "p1"), rapid.SampledFrom(paths).Draw(t, "p2")
		b1, b2 := rapid.SampledFrom(bodies).Draw(t, "b1"), rapid.SampledFrom(bodies).Draw(t, "b2")
		f1 := fingerprint(httptest.NewRequest(m1, p1, nil), []byte(b1))
		f2 := fingerprint(httptest.NewRequest(m2, p2, nil), []byte(b2))
		if same := m1 == m2 && p1 == p2 && b1 == b2; same != (f1 == f2) {
			t.Fatalf("(%s %s %q) vs (%s %s %q): same request = %v, same fingerprint = %v", m1, p1, b1, m2, p2, b2, same, f1 == f2)
		}
	})
}
