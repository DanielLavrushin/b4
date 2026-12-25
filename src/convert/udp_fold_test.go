package convert

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
)

func TestUDPFold_AUDPProfileJoinsTheTCPSetWithTheSameTargets(t *testing.T) {
	const (
		x    = " --hostlist-domains=x.com"
		xy   = " --hostlist-domains=x.com,y.com"
		quic = " --dpi-desync=fake --dpi-desync-repeats=11"
		tls  = " --dpi-desync=multisplit"
	)
	for _, c := range []struct {
		name, tool string
		profiles   []string
		want       []string
	}{
		{"UDP first", "zapret", []string{"--filter-udp=443" + x + quic, "--filter-tcp=80" + x + tls, "--filter-tcp=443" + x + tls},
			[]string{"80/443x11", "443/x6"}},
		{"UDP between", "zapret", []string{"--filter-tcp=80" + x + tls, "--filter-udp=443" + x + quic, "--filter-tcp=443" + x + tls},
			[]string{"80/443x11", "443/x6"}},
		{"UDP last", "zapret", []string{"--filter-tcp=80" + x + tls, "--filter-tcp=443" + x + tls, "--filter-udp=443" + x + quic},
			[]string{"80/443x11", "443/x6"}},
		{"the joint set takes the earlier place", "zapret", []string{"--filter-udp=443" + x + quic, "--filter-tcp=443" + xy + tls, "--filter-tcp=80" + x + tls},
			[]string{"80/443x11", "443/x6"}},
		{"the order of the list does not matter", "zapret", []string{"--filter-udp=443 --hostlist-domains=y.com,x.com" + quic, "--filter-tcp=443" + xy + tls},
			[]string{"443/443x11"}},
		{"other spellings of the same names", "zapret", []string{"--filter-udp=443 --hostlist-domains=X.com,y.COM." + quic, "--filter-tcp=443" + xy + tls},
			[]string{"443/443x11"}},
		{"byedpi, another spelling of the same name", "byedpi", []string{"-Ku -H:X.com -a3", "-An -Kt -H:x.com -s1+s"},
			[]string{"443/x3"}},
		{"two UDP profiles, one TCP profile", "zapret", []string{"--filter-udp=443" + x + quic, "--filter-udp=50000-50100" + x + " --dpi-desync=fake --dpi-desync-repeats=3", "--filter-tcp=443" + x + tls},
			[]string{"443/443x11", "/50000-50100x3"}},
		{"two UDP profiles, two TCP profiles", "zapret", []string{"--filter-udp=443" + x + quic, "--filter-udp=50000-50100" + x + " --dpi-desync=fake --dpi-desync-repeats=3", "--filter-tcp=80" + x + tls, "--filter-tcp=443" + x + tls},
			[]string{"80/443x11", "443/50000-50100x3"}},
		{"a joint set takes no second profile without targets", "zapret", []string{"--filter-tcp=443" + x + tls, "--filter-udp=443" + x + quic, "--filter-udp=3478 --dpi-desync=fake --dpi-desync-repeats=2"},
			[]string{"443/443x11", "-/3478x2"}},
		{"another list", "zapret", []string{"--filter-udp=443" + x + quic, "--filter-tcp=443" + xy + tls},
			[]string{"/443x11", "443/x6"}},
		{"another file", "zapret", []string{"--filter-udp=443 --hostlist=/a.txt --hostlist=/b.txt" + quic, "--filter-tcp=443 --hostlist=/b.txt" + tls},
			[]string{"-/443x11", "-443/x6"}},
		{"the same files", "zapret", []string{"--filter-udp=443 --hostlist=/a.txt --hostlist=/b.txt" + quic, "--filter-tcp=443 --hostlist=/a.txt --hostlist=/b.txt" + tls},
			[]string{"-443/443x11"}},
		{"an address of its own", "zapret", []string{"--filter-tcp=443" + x + tls, "--filter-udp=443 --ipset-ip=192.0.2.0/24" + x + quic},
			[]string{"443/x6", "/443x11"}},
		{"the same address file", "zapret", []string{"--filter-udp=443 --ipset=/a.txt" + quic, "--filter-tcp=443 --ipset=/a.txt" + tls},
			[]string{"-443/443x11"}},
		{"another IP version", "zapret", []string{"--filter-udp=443 --filter-l3=ipv6" + x + quic, "--filter-tcp=443 --filter-l3=ipv4" + x + tls},
			[]string{"/443x11", "443/x6"}},
		{"calls only", "zapret", []string{"--filter-udp=3478 --filter-l7=stun" + x + quic, "--filter-tcp=443" + x + tls},
			[]string{"/3478x11", "-443/x6"}},
		{"calls only, without a port filter", "zapret", []string{"--filter-l7=stun" + x + quic, "--filter-udp=443" + x + " --dpi-desync=fake --dpi-desync-repeats=3"},
			[]string{"/x11", "-/443x3"}},
		{"a TCP profile without a strategy, the UDP profile has no targets", "zapret", []string{"--filter-tcp=443" + x, "--filter-udp=443" + quic},
			[]string{"443/443x11"}},
		{"the TCP profile handles UDP too", "zapret", []string{"--filter-tcp=443 --filter-udp=50000" + x + " --dpi-desync=fake --dpi-desync-repeats=2", "--filter-udp=443" + x + quic},
			[]string{"443/50000x2", "/443x11"}},
		{"an earlier profile without port filters takes all UDP", "zapret", []string{x + tls, "--filter-udp=443" + x + quic},
			[]string{"/x6", "-/443x11"}},
		{"a later profile without port filters", "zapret", []string{"--filter-udp=443" + x + quic, x + tls},
			[]string{"/443x11"}},
		{"a skipped UDP profile", "zapret", []string{"--skip --filter-udp=443" + x + quic, "--filter-tcp=443" + x + tls},
			[]string{"-/443x11", "443/x6"}},
		{"a skipped TCP profile", "zapret", []string{"--filter-udp=443" + x + quic, "--skip --filter-tcp=80" + x + tls, "--filter-tcp=443" + x + tls},
			[]string{"443/443x11", "-80/x6"}},
		{"the TCP profile lists UDP ports without faking", "zapret", []string{"--filter-tcp=443 --filter-udp=50000" + x + tls, "--filter-udp=443" + x + quic},
			[]string{"443/50000x6", "/443x11"}},
		{"a UDP profile that does nothing comes first", "byedpi", []string{"-Ku -H:x.com", "-An -Ku -H:x.com -a3", "-An -Kt -H:x.com -s1+s"},
			[]string{"-/x6", "443/x3"}},
		{"a UDP profile without a strategy holds no place", "zapret", []string{"--filter-udp=443" + x, "--filter-tcp=443" + xy + tls, "--filter-tcp=80,443" + x + tls},
			[]string{"-/443x6", "443/x6", "80,443/x6"}},
		{"a TCP profile without a strategy", "zapret", []string{"--filter-tcp=443" + x, "--filter-udp=443" + x + quic},
			[]string{"-443/x6", "/443x11"}},
		{"a UDP profile that is a fallback", "byedpi", []string{"-Kt -H:y.com -s1+s", "-At -Ku -H:x.com -a3", "-An -Kt -H:x.com -s2"},
			[]string{"443/x6", "-/x3", "443/x6"}},
		{"a TCP profile that is a fallback", "byedpi", []string{"-Kt -H:y.com -s1+s", "-At -Kt -H:x.com -d1", "-An -Ku -H:x.com -a3"},
			[]string{"443/x6 > 1", "/x6", "/x3"}},
		{"byedpi for IPv4 only", "byedpi", []string{"-Ku,i -H:x.com -a3", "-An -Kt -H:x.com -s1+s"},
			[]string{"/x3", "443/x6"}},
		{"byedpi with a port filter", "byedpi", []string{"-Ku -V443 -H:x.com -a3", "-An -Kt -H:x.com -s1+s"},
			[]string{"443/443x3"}},
		{"byedpi with a port range and without targets", "byedpi", []string{"-Ku -V50000-50100 -a3", "-An -Kt -s1+s"},
			[]string{"-443/50000-50100x3"}},
		{"byedpi without a protocol, UDP later", "byedpi", []string{"-H:x.com -s1+s", "-An -Ku -H:x.com -a3"},
			[]string{"/x6", "-/x3"}},
		{"byedpi, the TCP profile fakes UDP itself", "byedpi", []string{"-Ku -V443 -H:x.com -a3", "-An -H:x.com -s1+s -a5"},
			[]string{"/443x3", "/x5"}},
		{"a byedpi port filter for both protocols gives way", "byedpi", []string{"-Ku -V50000-50100 -H:x.com -a3", "-An -Kt,u -V443 -H:x.com -s1+s"},
			[]string{"443/50000-50100x3"}},
		{"fallbacks move with their set", "byedpi", []string{"-Ku -H:x.com -a3", "-An -Kt -H:x.com,y.com -s1+s", "-At -d1", "-An -Kt -V80 -H:x.com -s2", "-At -d3"},
			[]string{"80/x3 > 1", "/x6", "443/x6 > 3", "/x6"}},
		{"byedpi, a TCP group whose -a never acts", "byedpi", []string{"-Ku -H:x.com -a3", "-An -Kt -H:x.com -s1+s -a5"},
			[]string{"443/x3"}},
		{"byedpi, other list files", "byedpi", []string{"-Ku -H /a.txt -a3", "-An -Kt -H /b.txt -s1+s"},
			[]string{"-/x3", "-443/x6"}},
		{"byedpi, other address files", "byedpi", []string{"-Ku -j /a.txt -a3", "-An -Kt -j /b.txt -s1+s"},
			[]string{"-/x3", "-443/x6"}},
		{"byedpi, the first group fakes UDP itself", "byedpi", []string{"-H:x.com -s1+s -a5", "-An -Ku -a3"},
			[]string{"/x5", "-/x3"}},
		{"byedpi, the UDP group has its own port", "byedpi", []string{"-Kt,u -V80 -H:x.com -s1+s", "-An -Ku -V443 -a3"},
			[]string{"80/443x3"}},
		{"byedpi, the UDP group with its own port comes first", "byedpi", []string{"-Ku -V443 -a3", "-An -Kt,u -V80 -H:x.com -s1+s"},
			[]string{"80/443x3"}},
		{"byedpi, the UDP group is for every port", "byedpi", []string{"-Kt,u -V443 -H:x.com -s1+s", "-An -Ku -a3"},
			[]string{"443/x3"}},
		{"byedpi, the first group fakes UDP on its own ports", "byedpi", []string{"-Kt,u -V50000-50100 -H:x.com -s1 -a20", "-An -Ku -H:x.com -a21", "-At -Ku -a22"},
			[]string{"50000-50100/50000-50100x20", "/x21", "-/x22"}},
		{"a TCP profile by its protocol", "zapret", []string{"--filter-l7=tls" + x + tls, "--filter-udp=443" + x + quic},
			[]string{"443/443x11"}},
		{"a UDP profile with a fallback stays", "byedpi", []string{"-Ku -H:x.com -a3", "-At -d1", "-An -Kt -H:x.com -s1+s"},
			[]string{"/x3 > 1", "/x6", "-443/x6"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sep := " --new "
			if c.tool == "byedpi" {
				sep = " "
			}
			res, err := Analyze(strings.Join(c.profiles, sep), Options{Tool: c.tool})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range res.Sets {
				line := fmt.Sprintf("%s/%sx%d", s.TCP.DPortFilter, s.UDP.DPortFilter, s.UDP.FakeSeqLength)
				if !s.Enabled {
					line = "-" + line
				}
				if s.Escalate.To != "" {
					line += " > " + strings.TrimPrefix(s.Escalate.To, "p")
				}
				got = append(got, line)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
			for _, n := range res.Notes {
				if n.Profile < 0 || n.Profile >= len(res.Sets) {
					t.Errorf("note %q points at profile %d of %d", n.Token, n.Profile, len(res.Sets))
				}
			}
			assertSetsSave(t, res)
		})
	}
}

func TestUDPFold_AFileOfAJointSetIsAskedForOnce(t *testing.T) {
	res := analyze(t, "--filter-udp=443 --hostlist=/l.txt --dpi-desync=fake --new --filter-tcp=443 --hostlist=/l.txt --dpi-desync=multisplit")
	if len(res.Unresolved) != 1 || res.Unresolved[0].Path != "/l.txt" || res.Unresolved[0].Profile != 0 {
		t.Fatalf("got %+v", res.Unresolved)
	}
}

func TestUDPFold_AJointSetIsBothProfilesConvertedAlone(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	some := func(options ...string) string {
		var out []string
		for _, o := range options {
			if r.Intn(4) == 0 {
				out = append(out, o)
			}
		}
		return " " + strings.Join(out, " ")
	}
	rows := func(res *Result, skip ...string) []string {
		var out []string
		for _, n := range res.Notes {
			if n.Token != "--new" && n.Token != "-An" && !slices.Contains(skip, n.Reason) {
				out = append(out, fmt.Sprintf("%s %s %s %v %v", n.Token, n.Status, n.Reason, n.Fields, n.Params))
			}
		}
		slices.Sort(out)
		return out
	}
	joined := map[string]int{}
	for range 3000 {
		tool, sep := "zapret", " --new "
		tcp := "--filter-tcp=443 --hostlist-domains=x.com --dpi-desync=" + []string{"fake", "multisplit", "fake,multidisorder", "syndata,multidisorder", "none,fake"}[r.Intn(5)] +
			some("--dpi-desync-ttl=5", "--dpi-desync-repeats=3", "--dpi-desync-fooling=badseq", "--dpi-desync-fooling=md5sig", "--dpi-desync-split-seqovl=1",
				"--dpi-desync-fake-quic=/tcp.bin", "--dpi-desync-any-protocol", "--dup=2", "--hostlist-exclude=/tcp.txt", "--bogus=1", "--dpi-desync-ttl=6")
		udp := "--filter-udp=443 --hostlist-domains=x.com --dpi-desync=" + []string{"fake", "fake,udplen", "ipfrag2", "tamper"}[r.Intn(4)] +
			some("--dpi-desync-ttl=3", "--dpi-desync-repeats=11", "--dpi-desync-fake-quic=/udp.bin", "--dpi-desync-fake-quic=0x0d0a", "--dpi-desync-fooling=badsum",
				"--dpi-desync-any-protocol", "--wssize=1:6", "--dup=4", "--dpi-desync-split-seqovl=5", "--hostlist-exclude=/udp.txt", "--bogus=2", "--dpi-desync-ttl=9", "--dpi-desync-repeats=12")
		if r.Intn(3) == 0 {
			tool, sep = "byedpi", " -An "
			tcp = "-Kt -H:x.com -s1+s" + some("-d3", "-f-1", "-t5", "-Mh", "-Y")
			udp = "-Ku -H:x.com -a3" + some("-a9", "-Mh", "-m1", "-t8", "-S", "-Qr", "-O1", "-l /f.bin", "-s1", "-d1", "-Y")
		}
		analyzed := func(line string) *Result {
			res, err := Analyze(line, Options{Tool: tool})
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			return res
		}
		onlyTCP, onlyUDP := analyzed(tcp), analyzed(udp)
		line := tcp + sep + udp
		if r.Intn(2) == 0 {
			line = udp + sep + tcp
		}
		res := analyzed(line)
		if len(res.Sets) != 1 {
			t.Fatalf("got %d sets, want one\n%s", len(res.Sets), line)
		}

		want, udpSet, got := onlyTCP.Sets[0], onlyUDP.Sets[0], res.Sets[0]
		want.UDP = udpSet.UDP
		skip := []string{"udpFoldedIntoSet", "protoUDPOnly"}
		if ttl := got.Faking.TTL; ttl != want.Faking.TTL {
			if ttl != udpSet.Faking.TTL || tcpUsesFakeTTL(&want) {
				t.Fatalf("the Fake TTL is %d, the profiles alone get %d for TCP and %d for UDP\n%s", ttl, want.Faking.TTL, udpSet.Faking.TTL, line)
			}
			want.Faking.TTL = ttl
			joined["TTL of the UDP profile"]++
		} else if ttl != udpSet.Faking.TTL && strings.Contains(udp, "-ttl=") && strings.Contains(udp, "=fake") {
			if len(profilesNoted(res.Notes, "udpFakeTTLShared")) == 0 {
				t.Fatalf("nothing says that the UDP fakes get the Fake TTL of the TCP profile\n%s", line)
			}
			skip = append(skip, "udpFakeTTLShared", "udpFakeTTLMapped")
			joined["TTL of the TCP profile"]++
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got  %+v\nwant %+v\n%s", got, want, line)
		}
		wantRows := append(rows(onlyTCP, append(skip, "udpDefaultFakes")...), rows(onlyUDP, skip...)...)
		slices.Sort(wantRows)
		if gotRows := rows(res, skip...); !slices.Equal(gotRows, wantRows) {
			t.Fatalf("got rows\n%s\nwant\n%s\n%s", strings.Join(gotRows, "\n"), strings.Join(wantRows, "\n"), line)
		}
		if len(profilesNoted(res.Notes, "udpFoldedIntoSet")) != 1 {
			t.Fatalf("nothing says that the UDP profile joined the set\n%s", line)
		}
		joined[tool]++
	}
	for _, kind := range []string{"zapret", "byedpi", "TTL of the UDP profile", "TTL of the TCP profile"} {
		if joined[kind] < 100 {
			t.Errorf("too few lines of one kind: %v", joined)
		}
	}
}

func TestUDPFold_RowsStandUnderTheSetOfTheirProfile(t *testing.T) {
	res := analyze(t, "--filter-udp=443 --hostlist-domains=x.com --dpi-desync=fake --dpi-desync-repeats=11 --bogus=1 "+
		"--new --filter-tcp=80 --hostlist-domains=y.com --dpi-desync=fake --dpi-desync-repeats=2 --bogus=2 "+
		"--new --filter-tcp=443 --hostlist-domains=x.com --dpi-desync=fake --dpi-desync-repeats=3 --bogus=3 "+
		"--new --filter-udp=443 --hostlist-domains=y.com --dpi-desync=fake --dpi-desync-repeats=12 --bogus=4 "+
		"--new --filter-tcp=443 --hostlist-domains=z.com --dpi-desync=fake --dpi-desync-repeats=4 --bogus=5")
	if len(res.Sets) != 3 {
		t.Fatalf("got %d sets, want 3", len(res.Sets))
	}
	for token, set := range map[string]int{
		"--dpi-desync-repeats=11": 0, "--bogus=1": 0, "--dpi-desync-repeats=3": 0, "--bogus=3": 0,
		"--dpi-desync-repeats=2": 1, "--bogus=2": 1, "--dpi-desync-repeats=12": 1, "--bogus=4": 1,
		"--dpi-desync-repeats=4": 2, "--bogus=5": 2,
	} {
		if n := noteFor(t, res, token); n.Profile != set {
			t.Errorf("%s stands under set %d, want %d", token, n.Profile+1, set+1)
		}
	}
	var joined []int
	for _, n := range res.Notes {
		if n.Reason == "udpFoldedIntoSet" {
			joined = append(joined, n.Profile)
		}
	}
	slices.Sort(joined)
	if !slices.Equal(joined, []int{0, 1}) {
		t.Errorf("the first two sets took a UDP profile in, the report says so once for each of %v", joined)
	}
}

func TestUDPFold_TypedDomainsFollowTheNumberOfTheSet(t *testing.T) {
	res, err := Analyze("--filter-udp=443 --hostlist-domains=x.com --dpi-desync=fake "+
		"--new --filter-tcp=443 --hostlist-domains=x.com --dpi-desync=multisplit "+
		"--new --filter-tcp=80 --dpi-desync=multisplit", Options{ProfileDomains: map[int][]string{1: {"z.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sets) != 2 || !slices.Equal(res.Sets[0].Targets.SNIDomains, []string{"x.com"}) || !slices.Equal(res.Sets[1].Targets.SNIDomains, []string{"z.com"}) {
		t.Errorf("got %+v, want x.com in the first of two sets and z.com in the second", res.Sets)
	}
}

func TestUDPFold_AFakeCountThatNeverActsIsReportedAsUnused(t *testing.T) {
	res := analyze(t, "ciadpi -Ku -H:x.com -a3 -An -Kt -H:x.com -s1+s -a5")
	if len(res.Sets) != 1 || noteFor(t, res, "-a3").Reason != "udpFakeCount" || noteFor(t, res, "-a5").Reason != "udpFakeUnused" {
		t.Errorf("got %d sets, -a3 %+v, -a5 %+v", len(res.Sets), noteFor(t, res, "-a3"), noteFor(t, res, "-a5"))
	}
}

func TestUDPFold_TheFakeTTLOfTheUDPProfileStaysOutOfTheTCPStrategy(t *testing.T) {
	const udp = "--filter-udp=443 --hostlist-domains=x.com --dpi-desync=fake --dpi-desync-ttl=3 --new --filter-tcp=443 --hostlist-domains=x.com "
	for _, c := range []struct {
		tcp    string
		ttl    uint8
		reason string
	}{
		{"--dpi-desync=multisplit", 3, "udpFakeTTLMapped"},
		{"--dpi-desync=fake --dpi-desync-fooling=badseq", 3, "udpFakeTTLMapped"},
		{"--dpi-desync=fake", 7, "udpFakeTTLShared"},
		{"--dpi-desync=fake --dpi-desync-ttl=5", 5, "udpFakeTTLShared"},
		{"--dpi-desync=fake --dpi-desync-ttl=5 --dpi-desync-fooling=badseq", 5, "udpFakeTTLShared"},
		{"--dpi-desync=fake --dpi-desync-ttl=3", 3, "udpFakeTTLMapped"},
		{"--dpi-desync=syndata,multidisorder --dpi-desync-split-seqovl=1 --dpi-desync-split-pos=2", 7, "udpFakeTTLShared"},
		{"--dpi-desync=fakedsplit --dpi-desync=fakeddisorder --dpi-desync-fooling=badseq", 7, "udpFakeTTLShared"},
		{"--dpi-desync=multisplit --dpi-desync=multidisorder", 3, "udpFakeTTLMapped"},
	} {
		res := analyze(t, udp+c.tcp)
		var reason string
		for _, n := range res.Notes {
			if strings.HasPrefix(n.Reason, "udpFakeTTL") {
				reason = n.Reason
			}
		}
		if len(res.Sets) != 1 || res.Sets[0].Faking.TTL != c.ttl || reason != c.reason {
			t.Errorf("%s: %d sets, faking.ttl=%d, %s, want one set, %d, %s", c.tcp, len(res.Sets), res.Sets[0].Faking.TTL, reason, c.ttl, c.reason)
		}
	}
}

func TestUDPFold_EachConnectionGetsTheStrategyZapretPicks(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	pick := func(options ...string) string { return options[r.Intn(len(options))] }
	checked := map[bool]int{}
	for range 2000 {
		type profile struct {
			udp   bool
			ports []config.PortRange
			host  string
		}
		profiles := make([]profile, 2+r.Intn(4))
		lines := make([]string, len(profiles))
		for i := range profiles {
			p := profile{udp: r.Intn(3) == 0, host: pick("x.com", "x.com", "y.com")}
			option, ports := "--filter-tcp=", pick("80", "443", "80,443", "400-500")
			if p.udp {
				option, ports = "--filter-udp=", pick("443", "443,50000-50100", "50000")
			}
			p.ports = config.ParsePortRanges(ports)
			profiles[i] = p
			lines[i] = fmt.Sprintf("%s%s --hostlist-domains=%s --dpi-desync=fake --dpi-desync-repeats=%d", option, ports, p.host, 20+i)
		}
		res, err := Analyze(strings.Join(lines, " --new "), Options{Tool: "zapret"})
		if err != nil {
			t.Fatal(err)
		}
		matcher := sni.NewSuffixSet(matchedConfig(res.Sets).Sets)
		for _, host := range []string{"x.com", "y.com"} {
			for _, udp := range []bool{false, true} {
				for _, port := range []uint16{80, 443, 450, 50000} {
					want := slices.IndexFunc(profiles, func(p profile) bool {
						return p.udp == udp && p.host == host &&
							slices.ContainsFunc(p.ports, func(r config.PortRange) bool { return port >= r.Min && port <= r.Max })
					})
					if want < 0 {
						continue
					}
					fits := sni.TakesTCPPort(port)
					if udp {
						fits = sni.TakesUDPPort(port)
					}
					_, set := matcher.MatchSNIOnPort(host, "", 0x0304, 4, fits)
					if set == nil {
						t.Fatalf("%s:%d udp=%v goes to no set, want profile %d\n%s", host, port, udp, want+1, strings.Join(lines, "\n"))
					}
					got := set.Faking.SNISeqLength
					if udp {
						got = set.UDP.FakeSeqLength
					}
					if got != 20+want || !udp && !set.Faking.SNI {
						t.Fatalf("%s:%d udp=%v goes to %s, which sends %d fakes, want profile %d\n%s", host, port, udp, set.Name, got, want+1,
							strings.Join(lines, "\n"))
					}
					checked[udp]++
				}
			}
		}
	}
	if checked[false] < 1000 || checked[true] < 1000 {
		t.Fatalf("too few connections of one kind: %v", checked)
	}
}
