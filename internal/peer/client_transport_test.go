package peer

import (
	"context"
	"github.com/dexianta/dxh/internal/store"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDialWindowStatusMapping(t *testing.T) {
	for status, want := range map[int]error{401: ErrWindowUnauthorized, 403: ErrWindowUnauthorized, 404: ErrWindowUnsupported, 501: ErrWindowUnsupported} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/prefix/api/peer/window" || r.Header.Get("Authorization") != "Bearer test" {
				t.Error("wrong peer route or token")
			}
			w.WriteHeader(status)
		}))
		_, err := NewClient().DialWindow(context.Background(), store.PeerRecord{URL: srv.URL + "/prefix", OutboundToken: "test"})
		srv.Close()
		if err != want {
			t.Errorf("%d: got %v, want %v", status, err, want)
		}
	}
}
