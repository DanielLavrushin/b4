package handler

import (
	"net"
	"net/http"
	"reflect"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
)

func dnsAnswersAPI(t *testing.T) *http.ServeMux {
	t.Helper()
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	mux := http.NewServeMux()
	api.mux = mux
	api.RegisterDnsApi()
	return mux
}

func TestDNSAnswersListTheAddressesSeenForEachAskedName(t *testing.T) {
	dns.Seen.Record("answers-a.example", []net.IP{net.ParseIP("192.0.2.10"), net.ParseIP("2001:db8::10")})
	dns.Seen.Record("answers-b.example", []net.IP{net.ParseIP("192.0.2.20")})
	mux := dnsAnswersAPI(t)

	rec := getJSON(t, mux, "/api/dns/answers?domain=Answers-A.example,answers-b.example.,never-asked.example")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var got map[string][]string
	decodeInto(t, rec, &got)
	want := map[string][]string{
		"answers-a.example": {"192.0.2.10", "2001:db8::10"},
		"answers-b.example": {"192.0.2.20"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDNSAnswersNeedAName(t *testing.T) {
	mux := dnsAnswersAPI(t)
	if rec := getJSON(t, mux, "/api/dns/answers"); rec.Code != http.StatusBadRequest {
		t.Fatalf("no name: %d %s", rec.Code, rec.Body.String())
	}
	rec := getJSON(t, mux, "/api/dns/answers?domain=nothing-seen.example")
	if rec.Code != http.StatusOK || rec.Body.String() != "{}\n" {
		t.Fatalf("unseen name: %d %q", rec.Code, rec.Body.String())
	}
}
