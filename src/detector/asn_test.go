package detector

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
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

func useCymruServer(t *testing.T, origins []string, description string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, _ := io.ReadAll(r.Body)
		answer := []string{description}
		if bytes.Contains(query, []byte("\x06origin")) {
			answer = origins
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
}

func TestLookupASNTakesTheMostSpecificOriginInAnyOrder(t *testing.T) {
	wide := "64500 | 93.184.0.0/16 | US | arin | 2010-01-01"
	narrow := "64501 | 93.184.216.0/24 | DE | ripencc | 2015-06-01"
	description := "64501 | DE | ripencc | 2015-06-01 | EXAMPLE-NET, DE"
	for name, origins := range map[string][]string{
		"wide first":   {wide, narrow},
		"narrow first": {narrow, wide},
	} {
		t.Run(name, func(t *testing.T) {
			useCymruServer(t, origins, description)
			got := lookupASN(context.Background(), 0, "93.184.216.34")
			want := asnInfo{ASN: "64501", Org: "EXAMPLE-NET, DE", Country: "DE"}
			if got != want {
				t.Fatalf("lookupASN = %+v, want %+v", got, want)
			}
		})
	}
}
