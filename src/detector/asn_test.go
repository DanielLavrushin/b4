package detector

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func txtAnswer(query []byte, txts []string) []byte {
	resp := append([]byte(nil), query...)
	resp[2] |= 0x80
	binary.BigEndian.PutUint16(resp[6:8], uint16(len(txts)))
	for _, s := range txts {
		resp = append(resp, 0xC0, 0x0C, 0, 16, 0, 1, 0, 0, 0, 60)
		resp = binary.BigEndian.AppendUint16(resp, uint16(len(s)+1))
		resp = append(resp, byte(len(s)))
		resp = append(resp, s...)
	}
	return resp
}

func useCymruServer(t *testing.T, origins []string, description func() string) *atomic.Int32 {
	t.Helper()
	var originQueries atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, _ := io.ReadAll(r.Body)
		answer := origins
		if bytes.Contains(query, []byte("\x06origin")) {
			originQueries.Add(1)
		} else {
			desc := description()
			if desc == "" {
				http.Error(w, "timed out", http.StatusGatewayTimeout)
				return
			}
			answer = []string{desc}
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(txtAnswer(query, answer))
	}))
	t.Cleanup(srv.Close)

	lists := EmbeddedLists()
	lists.CymruDoHServers = []string{srv.URL}
	listsMu.Lock()
	saved := currentLists
	currentLists = &lists
	listsMu.Unlock()
	asnCacheMu.Lock()
	savedCache := asnCache
	asnCache = map[string]asnInfo{}
	asnCacheMu.Unlock()
	t.Cleanup(func() {
		listsMu.Lock()
		currentLists = saved
		listsMu.Unlock()
		asnCacheMu.Lock()
		asnCache = savedCache
		asnCacheMu.Unlock()
	})
	return &originQueries
}

const (
	wideOrigin   = "64500 | 93.184.0.0/16 | US | arin | 2010-01-01"
	narrowOrigin = "64501 | 93.184.216.0/24 | DE | ripencc | 2015-06-01"
	narrowDesc   = "64501 | DE | ripencc | 2015-06-01 | EXAMPLE-NET, DE"
)

func TestLookupASNTakesTheMostSpecificOriginInAnyOrder(t *testing.T) {
	for name, origins := range map[string][]string{
		"wide first":   {wideOrigin, narrowOrigin},
		"narrow first": {narrowOrigin, wideOrigin},
	} {
		t.Run(name, func(t *testing.T) {
			useCymruServer(t, origins, func() string { return narrowDesc })
			got := lookupASN(context.Background(), 0, "93.184.216.34")
			want := asnInfo{ASN: "64501", Org: "EXAMPLE-NET, DE", Country: "DE"}
			if got != want {
				t.Fatalf("lookupASN = %+v, want %+v", got, want)
			}
		})
	}
}

func TestLookupASNAsksOnlyForTheOrgAgainAfterItsLookupFailed(t *testing.T) {
	var calls atomic.Int32
	originQueries := useCymruServer(t, []string{narrowOrigin}, func() string {
		if calls.Add(1) == 1 {
			return ""
		}
		return narrowDesc
	})
	if first := lookupASN(context.Background(), 0, "93.184.216.34"); first.ASN != "64501" || first.Org != "" {
		t.Fatalf("first lookup = %+v, want AS64501 without an org", first)
	}
	if second := lookupASN(context.Background(), 0, "93.184.216.34"); second.Org != "EXAMPLE-NET, DE" {
		t.Fatalf("second lookup = %+v: an empty org was kept, so a resolver on that network counts as hijacked until b4 restarts", second)
	}
	if n := originQueries.Load(); n != 1 {
		t.Fatalf("the origin was asked %d times; the cached ASN must be kept while only the org is asked again", n)
	}
}
