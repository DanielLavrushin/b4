package convert

import (
	"math/rand"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
)

func TestSharedHosts_ASetIsDisabledOnlyWhenNothingIsLeftForIt(t *testing.T) {
	const x = " --hostlist-domains=x.com --dpi-desync=fake"
	for _, c := range []struct {
		name, tool string
		profiles   []string
		first      []string
	}{
		{"HTTP and HTTPS", "zapret", []string{"--filter-tcp=80" + x, "--filter-tcp=443" + x}, []string{"", ""}},
		{"the same port twice", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=443" + x}, []string{"", "zapret #1"}},
		{"another spelling of the same name", "zapret", []string{"--filter-tcp=443 --hostlist-domains=X.com. --dpi-desync=fake", "--filter-tcp=443" + x}, []string{"", "zapret #1"}},
		{"a port inside an earlier range", "zapret", []string{"--filter-tcp=400-500" + x, "--filter-tcp=443" + x}, []string{"", "zapret #1"}},
		{"a range around an earlier port", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=400-500" + x}, []string{"", ""}},
		{"no port filter first", "zapret", []string{x, "--filter-tcp=443" + x}, []string{"", "zapret #1"}},
		{"two sets take the ports together", "zapret", []string{"--filter-tcp=80" + x, "--filter-tcp=443" + x, "--filter-tcp=80,443" + x}, []string{"", "", "zapret #1"}},
		{"the set named is one that takes a port", "zapret", []string{"--filter-tcp=80" + x, "--filter-tcp=443" + x, "--filter-tcp=443" + x}, []string{"", "", "zapret #2"}},
		{"a disabled set takes nothing", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=443 --hostlist-domains=x.com,y.com --hostcase", "--filter-tcp=443 --hostlist-domains=y.com --dpi-desync=fake"}, []string{"", "-", ""}},
		{"QUIC after TCP profiles with a longer list", "zapret", []string{"--filter-tcp=80 --hostlist-domains=x.com,y.com --dpi-desync=fake", "--filter-udp=443" + x}, []string{"", "zapret #1"}},
		{"TCP after a QUIC profile with a longer list", "zapret", []string{"--filter-udp=443 --hostlist-domains=x.com,y.com --dpi-desync=fake", "--filter-tcp=80" + x, "--filter-tcp=443" + x}, []string{"", "zapret #1", "zapret #1"}},
		{"UDP is left over, but the profile handles only TCP", "zapret", []string{"--filter-tcp=443 --filter-udp=443" + x, "--filter-tcp=443" + x}, []string{"", "zapret #1"}},
		{"UDP is left over, and the profile handles both", "zapret", []string{"--filter-tcp=443 --filter-udp=443" + x, "--filter-tcp=443 --filter-udp=50000" + x}, []string{"", ""}},
		{"a domain of its own", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=443 --hostlist-domains=x.com,y.com --dpi-desync=fake"}, []string{"", ""}},
		{"an address of its own", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=443 --ipset-ip=192.0.2.0/24" + x}, []string{"", ""}},
		{"the same address too", "zapret", []string{"--filter-tcp=443 --ipset-ip=192.0.2.0/24" + x, "--filter-tcp=443 --ipset-ip=192.0.2.0/24" + x}, []string{"", "zapret #1"}},
		{"a subdomain in a list of its own", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=443 --hostlist-domains=www.x.com --dpi-desync=fake"}, []string{"", ""}},
		{"a subdomain written twice in a list of its own", "zapret", []string{"--filter-tcp=443" + x, "--filter-tcp=443 --hostlist-domains=www.x.com,www.x.com --dpi-desync=fake"}, []string{"", ""}},
		{"a disabled set shares no subdomain", "zapret", []string{"--filter-tcp=443 --hostlist-domains=www.x.com --hostcase", "--filter-tcp=443" + x, "--filter-tcp=443 --hostlist-domains=www.x.com --dpi-desync=fake"}, []string{"-", "", ""}},
		{"IPv4 and IPv6", "zapret", []string{"--filter-l3=ipv4 --filter-tcp=443" + x, "--filter-l3=ipv6 --filter-tcp=443" + x}, []string{"", ""}},
		{"IPv6 is left over", "zapret", []string{"--filter-l3=ipv4 --filter-tcp=443" + x, "--filter-tcp=443" + x}, []string{"", ""}},
		{"both IP versions are taken", "zapret", []string{"--filter-l3=ipv4 --filter-tcp=443" + x, "--filter-l3=ipv6 --filter-tcp=443" + x, "--filter-tcp=443" + x}, []string{"", "", "zapret #1"}},
		{"both IP versions in one filter", "zapret", []string{"--filter-l3=ipv4,ipv6 --filter-tcp=443" + x, "--filter-tcp=443" + x}, []string{"", "zapret #1"}},
		{"byedpi fakes on UDP ports left over", "byedpi", []string{"-Kt,u -V443 -H:x.com -s1+s -a1", "-An -V443 -H:x.com -d1+s -a1"}, []string{"", ""}},
		{"byedpi port filters", "byedpi", []string{"-V80 -H:x.com -s1+s", "-An -V443 -H:x.com -d1+s"}, []string{"", ""}},
		{"a byedpi fallback with the host list of its set", "byedpi", []string{"-H:x.com -s1+s", "-At -H:x.com -d1+s"}, []string{"", ""}},
	} {
		sep := " --new "
		if c.tool == "byedpi" {
			sep = " "
		}
		res, err := Analyze(strings.Join(c.profiles, sep), Options{Tool: c.tool})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if len(res.Sets) != len(c.first) {
			t.Errorf("%s: %d sets, want %d", c.name, len(res.Sets), len(c.first))
			continue
		}
		shadowed := 0
		for i, want := range c.first {
			named := ""
			for _, n := range res.Notes {
				if n.Reason == "shadowedByEarlierSet" && n.Profile == i {
					named, _ = n.Params["other"].(string)
				}
			}
			if want != "" && want != "-" {
				shadowed++
			}
			if res.Sets[i].Enabled != (want == "") || named != strings.TrimPrefix(want, "-") {
				t.Errorf("%s: set %d enabled=%v, the note names %q, want %q", c.name, i+1, res.Sets[i].Enabled, named, want)
			}
		}
		counted := 0
		for _, w := range res.Warnings {
			if w.Code == "shadowedSets" {
				counted, _ = w.Params["count"].(int)
			}
		}
		if counted != shadowed {
			t.Errorf("%s: the warning counts %d sets, want %d", c.name, counted, shadowed)
		}
	}
}

func randomSharedHostsProfile(r *rand.Rand) string {
	pick := func(options ...string) string { return options[r.Intn(len(options))] }
	tcp := r.Intn(4) > 0
	var opts []string
	if tcp {
		opts = append(opts, "--filter-tcp="+pick("80", "443", "443", "80,443", "400-500", "1-65535"))
	}
	if !tcp || r.Intn(4) == 0 {
		opts = append(opts, "--filter-udp="+pick("443", "443", "443,50000-50100", "50000"))
	}
	if r.Intn(3) == 0 {
		opts = append(opts, "--filter-l3="+pick("ipv4", "ipv6"))
	}
	if r.Intn(6) == 0 {
		opts = append(opts, "--ipset-ip="+pick("192.0.2.0/24", "198.51.100.0/24", "192.0.2.0/24,198.51.100.0/24"))
	}
	opts = append(opts, "--hostlist-domains="+pick("x.com", "x.com", "y.com", "x.com,y.com", "www.x.com", "www.x.com,x.com"))
	return strings.Join(append(opts, "--dpi-desync=fake"), " ")
}

func matchedConfig(sets []config.SetConfig) *config.Config {
	cfg := &config.Config{}
	for i := range sets {
		set := sets[i]
		set.Targets.DomainsToMatch = set.Targets.SNIDomains
		set.Targets.IpsToMatch = set.Targets.IPs
		cfg.Sets = append(cfg.Sets, &set)
	}
	cfg.BuildSetPortRanges()
	return cfg
}

func getsAConnection(res *Result, i int) bool {
	handles := func(option string) bool {
		return slices.ContainsFunc(res.Notes, func(n Note) bool { return n.Profile == i && strings.HasPrefix(n.Token, option) })
	}
	cfg := matchedConfig(res.Sets)
	set := cfg.Sets[i]
	set.Enabled = true
	matcher := sni.NewSuffixSet(cfg.Sets)

	for _, ip := range set.Targets.IPs {
		addr, _, _ := net.ParseCIDR(ip)
		if _, got := matcher.MatchIP(addr); got == set {
			return true
		}
	}
	for _, host := range set.Targets.SNIDomains {
		for _, version := range []uint8{4, 6} {
			for _, port := range []uint16{80, 400, 443, 500, 8443, 50000, 50050} {
				if handles("--filter-tcp") {
					if _, got := matcher.MatchSNIOnPort(host, "", 0x0304, version, sni.TakesTCPPort(port)); got == set {
						return true
					}
				}
				if handles("--filter-udp") {
					if _, got := matcher.MatchSNIOnPort(host, "", 0x0304, version, sni.TakesUDPPort(port)); got == set {
						return true
					}
				}
			}
		}
	}
	return false
}

func TestSharedHosts_TheVerdictAgreesWithTheMatcher(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	enabled, disabled, folded := 0, 0, 0
	for range 4000 {
		lines := make([]string, 2+r.Intn(4))
		for i := range lines {
			lines[i] = randomSharedHostsProfile(r)
		}
		text := strings.Join(lines, " --new ")
		res, err := Analyze(text, Options{Tool: "zapret"})
		if err != nil {
			t.Fatalf("Analyze(%q): %v", text, err)
		}
		folded += len(lines) - len(res.Sets)
		for i, set := range res.Sets {
			if set.Enabled {
				enabled++
			} else {
				disabled++
			}
			if gets := getsAConnection(res, i); gets != set.Enabled {
				t.Fatalf("set %d enabled=%v, but the matcher gives it a connection: %v\n%s", i+1, set.Enabled, gets,
					strings.Join(lines, "\n"))
			}
		}
	}
	if enabled < 1000 || disabled < 1000 || folded < 200 {
		t.Fatalf("too few cases of one kind to check anything: %d enabled, %d disabled, %d folded", enabled, disabled, folded)
	}
}

func TestSharedHosts_EveryTCPConnectionGetsTheProfileTheSourcePicks(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	pick := func(options ...string) string { return options[r.Intn(len(options))] }
	covers := func(host string) func(string) bool {
		return func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }
	}
	handled := map[string]int{}
	for n := range 8000 {
		tool := []string{"zapret", "byedpi"}[n%2]
		lines := make([]string, 2+r.Intn(4))
		hosts := make([][]string, len(lines))
		ports := make([]config.PortRange, len(lines))
		for i := range lines {
			list := pick("x.com", "x.com,www.x.com", "x.com,a.b.x.com", "www.x.com,x.com,y.com", "y.com", "x.com,y.com")
			filter := pick("80", "443", "443", "400-500", "1-65535")
			ports[i] = config.ParsePortRanges(filter)[0]
			hosts[i] = strings.Split(list, ",")
			if tool == "zapret" {
				lines[i] = "--filter-tcp=" + filter + " --hostlist-domains=" + list + " --dpi-desync=fake"
				continue
			}
			lines[i] = "-V" + filter + " -H:" + list + " " + pick("-s1+s", "-d1+s", "-o1", "-r1+s")
			if i > 0 && r.Intn(2) == 0 {
				lines[i] = "-At " + lines[i]
				hosts[i] = nil
			} else if i > 0 {
				lines[i] = "-An " + lines[i]
			}
		}
		text := strings.Join(lines, map[string]string{"zapret": " --new ", "byedpi": " "}[tool])
		res, err := Analyze(text, Options{Tool: tool})
		if err != nil {
			t.Fatal(err)
		}
		cfg := matchedConfig(res.Sets)
		matcher := sni.NewSuffixSet(cfg.Sets)
		for _, host := range []string{"x.com", "www.x.com", "a.www.x.com", "a.b.x.com", "b.x.com", "y.com"} {
			for _, port := range []uint16{80, 400, 443, 8443} {
				want := -1
				for i := range lines {
					if want < 0 && slices.ContainsFunc(hosts[i], covers(host)) && port >= ports[i].Min && port <= ports[i].Max {
						want = i
					}
				}
				_, set := matcher.MatchSNIOnPort(host, "", 0x0304, 4, sni.TakesTCPPort(port))
				if got := slices.Index(cfg.Sets, set); got != want {
					t.Fatalf("%s:%d goes to set %d, %s picks profile %d\n%s", host, port, got+1, tool, want+1, text)
				}
				if want >= 0 {
					handled[tool]++
				}
			}
		}
	}
	if handled["zapret"] < 10000 || handled["byedpi"] < 10000 {
		t.Fatalf("too few connections had a profile: %v", handled)
	}
}

func TestSharedHosts_AFallbackTakesNoConnectionFromTheStart(t *testing.T) {
	for _, c := range []struct {
		text    string
		set     int
		enabled bool
		targets []string
		dropped bool
	}{
		{"-V443 -H:x.com -s1+s -At -H:x.com -d1+s", 1, true, nil, true},
		{"-V443 -H:x.com -s1+s -At -H:x.com,z.com -d1+s", 1, true, nil, true},
		{"-V443 -H:x.com -s1+s -At -d1+s", 1, true, nil, false},
		{"-H:x.com -j:192.0.2.0/24 -s1+s -At -j:192.0.2.5/32 -d1+s", 1, true, nil, true},
		{"-V443 -H:x.com -s1+s -At -H:x.com,z.com -s1+s", 1, false, nil, true},
		{"-H:x.com -s1+s -At -H:x.com,z.com -d1+s -An -H:z.com -o1", 2, true, []string{"z.com"}, false},
		{"-H:x.com -At -H:x.com -d1+s", 1, true, []string{"x.com"}, false},
		{"-H:x.com -At -H:x.com -d1+s -At -H:x.com,z.com -o1", 2, true, nil, true},
		{"-H:x.com -At -o1 -At -H:x.com,y.com -r1+s", 2, true, []string{"x.com", "y.com"}, false},
		{"-H:x.com --foo -At -o1 -At -H:x.com -r1+s", 2, true, []string{"x.com"}, false},
		{"-At -H:x.com -d1+s -At -H:x.com,z.com -o1", 2, true, []string{"z.com"}, true},
		{"-V443 -H:x.com -s1+s -An -V80 -H:x.com -At -H:x.com -d1+s", 2, true, []string{"x.com"}, false},
		{"-s1+s -At -H:x.com,typed.org,www.typed.org -d1+s", 1, true, []string{"x.com"}, true},
		{"-s1+s -At -d1+s -An -H:x.com -o1 -At -H:x.com,z.com -r1+s", 3, true, nil, true},
		{"-s1+s -At -j:192.0.2.0/24 -d1+s -At -j:192.0.2.0/24,198.51.100.0/24 -o1", 2, true, []string{"198.51.100.0/24"}, true},
	} {
		res, err := Analyze(c.text, Options{Tool: "byedpi", Domains: []string{"typed.org"}})
		if err != nil {
			t.Fatal(err)
		}
		set := res.Sets[c.set]
		if got := slices.Concat(set.Targets.SNIDomains, set.Targets.IPs); set.Enabled != c.enabled || !slices.Equal(got, c.targets) {
			t.Errorf("%s: set %d is enabled=%v with %v, want %v with %v", c.text, c.set+1, set.Enabled, got, c.enabled, c.targets)
		}
		if got := profilesNoted(res.Notes, "targetsDroppedOnFallback")[c.set]; got != c.dropped {
			t.Errorf("%s: the report says that targets were left out: %v, want %v", c.text, got, c.dropped)
		}
	}
}
