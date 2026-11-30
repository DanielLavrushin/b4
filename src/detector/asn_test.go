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
	"time"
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
	savedCache, savedTried := asnCache, asnOrgTried
	asnCache, asnOrgTried = map[string]asnInfo{}, map[string]time.Time{}
	asnCacheMu.Unlock()
	t.Cleanup(func() {
		listsMu.Lock()
		currentLists = saved
		listsMu.Unlock()
		asnCacheMu.Lock()
		asnCache, asnOrgTried = savedCache, savedTried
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

func TestLookupASNAsksForAMissingOrgAgainOnlyAfterAPause(t *testing.T) {
	const ip = "93.184.216.34"
	var orgQueries atomic.Int32
	originQueries := useCymruServer(t, []string{narrowOrigin}, func() string {
		if orgQueries.Add(1) == 1 {
			return ""
		}
		return narrowDesc
	})
	if first := lookupASN(context.Background(), 0, ip); first.ASN != "64501" || first.Org != "" {
		t.Fatalf("first lookup = %+v, want AS64501 without an org", first)
	}
	if again := lookupASN(context.Background(), 0, ip); again.ASN != "64501" || orgQueries.Load() != 1 {
		t.Fatalf("a lookup right after the failed one = %+v after %d org queries: the probes of one run must not each wait on Cymru again", again, orgQueries.Load())
	}

	asnCacheMu.Lock()
	asnOrgTried[ip] = time.Now().Add(-asnOrgRetry)
	asnCacheMu.Unlock()
	if later := lookupASN(context.Background(), 0, ip); later.Org != "EXAMPLE-NET, DE" {
		t.Fatalf("a lookup after the pause = %+v: an empty org was kept, so a resolver on that network counts as hijacked until b4 restarts", later)
	}
	if n := originQueries.Load(); n != 1 {
		t.Fatalf("the origin was asked %d times; the cached ASN must be kept while only the org is asked again", n)
	}
}

func TestLookupASNKeepsTheOrgAnotherLookupStoredMeanwhile(t *testing.T) {
	const ip = "93.184.216.34"
	full := asnInfo{ASN: "64501", Org: "EXAMPLE-NET, DE", Country: "DE"}
	useCymruServer(t, []string{narrowOrigin}, func() string {
		asnCacheMu.Lock()
		asnCache[ip] = full
		asnCacheMu.Unlock()
		return ""
	})
	if got := lookupASN(context.Background(), 0, ip); got != full {
		t.Fatalf("lookup = %+v, want the entry another lookup stored meanwhile, %+v", got, full)
	}
	asnCacheMu.Lock()
	kept := asnCache[ip]
	asnCacheMu.Unlock()
	if kept != full {
		t.Fatalf("cache = %+v: a lookup whose org failed overwrote the complete entry", kept)
	}
}
