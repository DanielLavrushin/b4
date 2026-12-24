package nfq

import (
	"bytes"
	crand "crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"math"
	"math/rand"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/utils"
	"golang.org/x/crypto/cryptobyte"
)

const (
	stepPayload    = "payload"
	stepDesync     = "desync"
	stepWindow     = "window"
	stepFakeHello  = "fake_hello"
	stepSplit      = "split:"
	stepPostDesync = "post_desync"
	stepSynFake    = "syn_fake"
	stepSynMD5     = "syn_md5"
	stepSyn        = "syn"
	stepHello      = "hello"
	stepSegment    = "segment"
	stepDecoy      = "decoy"
	stepShadow     = "shadow"
	stepOOB        = "oob"
	stepInitial    = "initial"
	stepFragment   = "fragment"
	stepUDPFake    = "udp_fake"
	stepCoalesced  = "coalesced"
	stepDatagram   = "datagram"
)

const (
	SynMatchAlways = "always"
	SynMatchNever  = "never"
	SynMatchKnown  = "known"
)

const (
	QUICMatchDomain     = "domain"
	QUICMatchAddress    = "address"
	QUICMatchPort       = "port"
	QUICMatchNone       = "none"
	QUICMatchPortFilter = "port_filter"
	QUICMatchCalls      = "calls"
)

const (
	HostMatchAddress     = "address"
	HostMatchLearned     = "learned"
	HostMatchNone        = "none"
	HostMatchTLSFilter   = "tls_filter"
	HostMatchEscalated   = "escalated"
	HostMatchQUICBySNI   = "quic_by_sni"
	HostMatchQUICRouted  = "quic_routed"
	HostMatchQUICRefused = "quic_refused"
)

const (
	QUICRouteBlocked = "blocked"
	QUICRouteRouted  = "routed"
	QUICRouteRefused = "refused"
)

const (
	previewISN        = uint32(0x5ee0_0000)
	previewTTL        = 64
	previewTSv        = uint32(0x1000_0000)
	previewTCPh       = 32
	previewMaxPackets = 256
	previewQUICSize   = 1200
)

var (
	previewSrc = net.IPv4(192, 168, 1, 20)
	previewDst = net.IPv4(203, 0, 113, 10)
)

func (w *Worker) step(name string, packet []byte) {
	if w.onStep != nil {
		w.onStep(name, packet)
	}
}

func (w *Worker) tracef(format string, a ...any) {
	if !w.quiet {
		log.Tracef(format, a...)
	}
}

func (w *Worker) warnf(format string, a ...any) {
	if !w.quiet {
		log.Warnf(format, a...)
	}
}

func (w *Worker) sleep(d time.Duration) {
	if w.clock != nil {
		w.clock(d)
		return
	}
	time.Sleep(d)
}

func (w *Worker) rand() *rand.Rand {
	if w.seed != 0 {
		return rand.New(rand.NewSource(w.seed))
	}
	return utils.NewRand()
}

type PreviewField struct {
	Name  string `json:"name"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

type PreviewPacket struct {
	AtUs       int64          `json:"at_us"`
	Step       string         `json:"step"`
	Fake       bool           `json:"fake"`
	Flags      []string       `json:"flags"`
	Seq        int            `json:"seq"`
	Len        int            `json:"len"`
	TTL        int            `json:"ttl"`
	BadSum     bool           `json:"bad_checksum,omitempty"`
	Window     int            `json:"window"`
	Scale      int            `json:"scale"`
	MD5        bool           `json:"md5,omitempty"`
	SACK       bool           `json:"sack,omitempty"`
	TSDelta    int64          `json:"ts_delta,omitempty"`
	Overlap    int            `json:"overlap,omitempty"`
	Fragment   bool           `json:"fragment,omitempty"`
	FragOffset int            `json:"frag_offset,omitempty"`
	SNI        string         `json:"sni,omitempty"`
	SNIStart   int            `json:"sni_start,omitempty"`
	Layout     []PreviewField `json:"layout,omitempty"`
}

type Preview struct {
	HelloLen   int             `json:"hello_len"`
	RealLen    int             `json:"real_len"`
	SNIStart   int             `json:"sni_start"`
	SNIEnd     int             `json:"sni_end"`
	SNI        string          `json:"sni,omitempty"`
	Layout     []PreviewField  `json:"layout"`
	Strategy   string          `json:"strategy"`
	SynMatch   string          `json:"syn_match"`
	SynMatched bool            `json:"syn_matched"`
	SynChanges bool            `json:"syn_changes,omitempty"`
	Routed     bool            `json:"routed,omitempty"`
	Blocked    bool            `json:"blocked,omitempty"`
	Duplicate  int             `json:"duplicate,omitempty"`
	Untouched  bool            `json:"untouched,omitempty"`
	OutsideTLS bool            `json:"outside_tls_filter,omitempty"`
	PortFilter bool            `json:"port_filter,omitempty"`
	WSSize     bool            `json:"wssize,omitempty"`
	TUN        bool            `json:"tun,omitempty"`
	Truncated  bool            `json:"truncated,omitempty"`
	Syn        []PreviewPacket `json:"syn"`
	Hello      []PreviewPacket `json:"hello"`
	QUIC       *PreviewQUIC    `json:"quic,omitempty"`
	UDP        *PreviewUDP     `json:"udp,omitempty"`
}

type PreviewQUIC struct {
	Len            int             `json:"len"`
	SNIStart       int             `json:"sni_start"`
	SNIEnd         int             `json:"sni_end"`
	SNI            string          `json:"sni,omitempty"`
	Layout         []PreviewField  `json:"layout"`
	Mode           string          `json:"mode"`
	Match          string          `json:"match"`
	Route          string          `json:"route,omitempty"`
	Packets        []PreviewPacket `json:"packets"`
	Truncated      bool            `json:"truncated,omitempty"`
	FakePayloadLen int             `json:"fake_payload_len,omitempty"`
}

type PreviewOptions struct {
	AddressKnown          bool
	TUN                   bool
	HelloOutsideTLSFilter bool
	EscalatedFrom         *config.SetConfig
	QUICTaker             *config.SetConfig
	UDPSample             string
	Seed                  int64
}

type previewRecorder struct {
	now     time.Duration
	step    string
	real    []byte
	out     []PreviewPacket
	split   string
	dropped bool
}

func (r *previewRecorder) begin(step string) {
	r.now = 0
	r.step = step
	r.out = nil
}

func (r *previewRecorder) advance(d time.Duration) {
	r.now += max(d, 0)
}

func (r *previewRecorder) onStep(step string, packet []byte) {
	if step == stepPayload {
		ihl := int(packet[0]&0x0f) * 4
		r.real = append([]byte(nil), packet[ihl+int(packet[ihl+12]>>4)*4:]...)
		return
	}
	if name, ok := strings.CutPrefix(step, stepSplit); ok {
		r.split = name
	}
	r.step = step
}

func (r *previewRecorder) record(packet []byte) {
	if len(r.out) >= previewMaxPackets {
		r.dropped = true
		return
	}
	r.out = append(r.out, describePreviewPacket(packet, r.step, r.now, r.real))
}

func PreviewSynMatch(set *config.SetConfig) string {
	t := &set.Targets
	switch {
	case !previewListsDomains(set):
		return SynMatchAlways
	case t.DomainOnly && !set.DeclaresIPTargets():
		return SynMatchNever
	default:
		return SynMatchKnown
	}
}

func PreviewUnlistedHost(set *config.SetConfig) (tcp, quic string) {
	return unlistedTCP(set), unlistedQUIC(set)
}

func unlistedTCP(set *config.SetConfig) string {
	ip := set.DeclaresIPTargets()
	blocks := previewBlocks(set)
	switch {
	case !ip && (set.Targets.DomainOnly || blocks):
		return HostMatchNone
	case !blocks && !set.RoutingHandsOffPackets() && !duplicatesPackets(set) && !set.MatchesTLSVersion(tls.VersionTLS13):
		return HostMatchTLSFilter
	case ip:
		return HostMatchAddress
	}
	return HostMatchLearned
}

func unlistedQUIC(set *config.SetConfig) string {
	mode := set.RoutingModeOrDefault()
	switch {
	case set.DeclaresIPTargets():
		return HostMatchAddress
	case set.Targets.DomainOnly:
		return HostMatchNone
	case set.UDP.FilterQUIC == config.QUICFilterAll:
		return HostMatchLearned
	case !set.RoutingHandsOffPackets():
	case !config.RoutingUsesTProxy(mode), set.Routing.Upstream.UDP:
		return HostMatchQUICRouted
	case mode == config.RoutingModeProxy:
		return HostMatchQUICRefused
	}
	return HostMatchQUICBySNI
}

func PreviewQUICMatch(set *config.SetConfig) string {
	switch {
	case set.SelectsL7() && !set.DeclaresDestinationTargets():
		return QUICMatchCalls
	case !set.MatchesUDPDPort(443):
		return QUICMatchPortFilter
	case previewListsDomains(set):
		return QUICMatchDomain
	case set.DeclaresIPTargets():
		return QUICMatchAddress
	case len(set.UDPPortRanges) > 0 && !set.RoutesUDPByPort():
		return QUICMatchPort
	}
	return QUICMatchNone
}

func previewEscalatedSynMatch(from *config.SetConfig) string {
	if from.Targets.DomainOnly {
		return SynMatchNever
	}
	return SynMatchKnown
}

func PreviewTakes443(from *config.SetConfig) (tcp, quic bool) {
	return previewTakes443(from.TCP.DPortFilter), previewTakes443(from.UDP.DPortFilter)
}

func PreviewEscalatesQUIC(taker *config.SetConfig) bool {
	return taker != nil && !routingBlocks(taker)
}

func RunPreview(set *config.SetConfig, hello []byte, opts PreviewOptions) *Preview {
	escTCP, escQUIC := false, false
	if opts.EscalatedFrom != nil {
		escTCP, _ = PreviewTakes443(opts.EscalatedFrom)
		escQUIC = PreviewEscalatesQUIC(opts.QUICTaker)
	}
	p := &Preview{HelloLen: len(hello), RealLen: len(hello), SynMatch: PreviewSynMatch(set), TUN: opts.TUN}
	if escTCP {
		p.SynMatch = previewEscalatedSynMatch(opts.EscalatedFrom)
	}
	p.describeHello(hello)
	p.SynChanges = previewChangesSyn(set, opts.TUN)
	switch p.SynMatch {
	case SynMatchAlways:
		p.SynMatched = true
	case SynMatchKnown:
		p.SynMatched = opts.AddressKnown || !p.SynChanges
	}
	if opts.Seed != 0 {
		set = previewSettled(set, opts.Seed)
	}
	rec := &previewRecorder{}
	defer func() { p.Truncated = rec.dropped }()
	w := NewWorkerWithQueue(&config.Config{}, 0)
	defer w.cancel()
	w.streams = newStreamStartCache()
	w.sock = sock.NewRecordingSender(rec.record)
	w.onStep = rec.onStep
	w.clock = rec.advance
	w.seed = opts.Seed
	w.quiet = true
	p.QUIC = w.previewQUIC(previewBounded(set), rec, hello, escQUIC)
	p.UDP = w.previewUDP(previewBounded(set), rec, opts.UDPSample)

	if previewBlocks(set) && (escTCP || set.DeclaresIPTargets() || previewListsDomains(set) && previewTakes443(set.TCP.DPortFilter)) {
		p.Blocked = true
		return p
	}
	if set.RoutingHandsOffPackets() {
		p.Routed = true
		return p
	}

	syn := previewSynPacket()
	data := previewDataPacket(hello)
	if !escTCP && !previewTakes443(set.TCP.DPortFilter) {
		p.PortFilter, p.SynMatched, p.Untouched = true, false, true
		rec.begin(stepSyn)
		rec.record(syn)
		p.Syn = rec.out
		rec.begin(stepHello)
		rec.real = hello
		rec.record(data)
		p.Hello = rec.out
		return p
	}
	w.streams.Open(syn, 20, time.Now())

	if p.SynMatched && duplicatesPackets(set) {
		p.Duplicate = set.TCP.Duplicate.Count
		copies := min(set.TCP.Duplicate.Count, previewMaxPackets+1)
		rec.begin(stepSyn)
		for range copies {
			rec.record(syn)
		}
		p.Syn = rec.out
		rec.begin(stepHello)
		rec.real = hello
		for range copies {
			rec.record(data)
		}
		p.Hello = rec.out
		return p
	}

	set = previewBounded(set)
	p.WSSize = p.SynMatched && !opts.TUN && wsSizeApplies(set)
	helloRewritten := false
	if p.WSSize {
		wsSizeApply(syn, 20, 40, set.TCP.WSSize)
		before, after := wsSizeApply(data, 20, previewTCPh, set.TCP.WSSize)
		helloRewritten = before != after
	}

	rec.begin(stepSyn)
	switch {
	case !p.SynMatched:
		rec.record(syn)
	case needsTCPSynInjection(set):
		if set.TCP.DropSACK {
			syn = stripSACK(syn, IPv4)
		}
		if set.TCP.SynFake {
			rec.step = stepSynFake
			w.sendFakeSyn(set, syn, 20, int(syn[20+12]>>4)*4)
		}
		if set.Faking.TCPMD5 {
			rec.step = stepSynMD5
			w.sendFakeSynWithMD5(set, syn, 20, previewDst)
		}
		rec.step = stepSyn
		rec.record(syn)
	case !previewBlocks(set) && needsTCPInjection(set) && needsPayloadlessInjection(set):
		rec.record(stripSACK(syn, IPv4))
	default:
		rec.record(syn)
	}
	p.Syn = rec.out

	rec.begin(stepHello)
	rec.real = hello
	p.OutsideTLS = opts.HelloOutsideTLSFilter || (p.SynMatch == SynMatchAlways && (set.DeclaresIPTargets() || set.TCP.DPortFilter != "") && !set.MatchesTLSVersion(tls.VersionTLS13))
	if p.OutsideTLS || previewBlocks(set) || !needsTCPInjection(set) {
		p.Untouched = !helloRewritten
		rec.record(data)
		p.Hello = rec.out
		return p
	}
	if set.TCP.DropSACK {
		data = stripSACK(data, IPv4)
	}
	if burst := w.injectTCP(set, data, previewDst, true); burst != nil {
		burst()
	}
	p.Hello = rec.out
	if opts.Seed != 0 {
		previewHoldSequences(set, p.Hello, w.rand())
	}
	for i := range p.Hello {
		if p.Hello[i].Overlap > 0 {
			p.Hello[i].Overlap = min(set.Fragmentation.SeqOverlapLength, p.Hello[i].Len)
		}
	}
	p.Strategy = rec.split
	p.RealLen = len(rec.real)
	if !bytes.Equal(rec.real, hello) {
		p.describeHello(rec.real)
	}
	return p
}

func previewChangesSyn(set *config.SetConfig, tun bool) bool {
	return duplicatesPackets(set) || needsTCPSynInjection(set) || needsPayloadlessInjection(set) || !tun && wsSizeApplies(set) && previewRewrites(set.TCP.WSSize)
}

func previewRewrites(ws config.WSSizeConfig) bool {
	synBefore, synAfter := wsSizeApply(previewSynPacket(), 20, 40, ws)
	dataBefore, dataAfter := wsSizeApply(previewDataPacket(nil), 20, previewTCPh, ws)
	return synBefore != synAfter || dataBefore != dataAfter
}

func previewSettled(set *config.SetConfig, seed int64) *config.SetConfig {
	c := *set
	f := &c.Fragmentation
	draw := func(i, n int) int { return rand.New(rand.NewSource(seed*32 + int64(i))).Intn(n) }
	for i, r := range [][2]*int{
		{&c.TCP.Seg2Delay, &c.TCP.Seg2DelayMax},
		{&c.UDP.Seg2Delay, &c.UDP.Seg2DelayMax},
		{&f.SNIPosition, &f.SNIPositionMax},
		{&f.OOBPosition, &f.OOBPositionMax},
		{&f.TLSRecordPosition, &f.TLSRecordPositionMax},
		{&f.Combo.FirstDelayMs, &f.Combo.FirstDelayMsMax},
		{&f.Combo.JitterMaxUs, &f.Combo.JitterMaxUsMax},
		{&f.Combo.FakePerSegCount, &f.Combo.FakePerSegCountMax},
		{&f.Disorder.FakePerSegCount, &f.Disorder.FakePerSegCountMax},
	} {
		if span := *r[1] - *r[0]; span > 0 && span < math.MaxInt {
			*r[0] += draw(i+1, span+1)
		}
		*r[1] = 0
	}
	if n := len(f.StrategyPool); n > 0 {
		f.StrategyPool = []string{f.StrategyPool[draw(0, n)]}
	}
	return &c
}

func previewHoldSequences(set *config.SetConfig, pkts []PreviewPacket, r *rand.Rand) {
	fakeHello := int(int32(r.Uint32()))
	for i := range pkts {
		switch p := &pkts[i]; {
		case p.Step == stepFakeHello && set.Faking.Strategy == "randseq" && set.Faking.SeqOffset == 0:
			p.Seq = fakeHello
		case p.Step == stepDesync && slices.Equal(p.Flags, []string{"ACK"}):
			p.Seq = int(int32(r.Uint32()))
		}
	}
}

func previewBounded(set *config.SetConfig) *config.SetConfig {
	c := *set
	limit := previewMaxPackets + 1
	c.Faking.SNISeqLength = min(c.Faking.SNISeqLength, limit)
	c.TCP.Desync.Count = min(c.TCP.Desync.Count, limit)
	c.UDP.FakeSeqLength = min(c.UDP.FakeSeqLength, limit)
	for _, n := range []*int{&c.Fragmentation.Combo.FakePerSegCount, &c.Fragmentation.Combo.FakePerSegCountMax, &c.Fragmentation.Disorder.FakePerSegCount, &c.Fragmentation.Disorder.FakePerSegCountMax} {
		*n = min(*n, limit)
	}
	return &c
}

func (w *Worker) previewQUIC(set *config.SetConfig, rec *previewRecorder, hello []byte, escalated bool) *PreviewQUIC {
	initial, layout := previewQUICInitial(hello)
	raw := sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, 443, initial)
	if initial == nil || raw == nil {
		return nil
	}
	q := &PreviewQUIC{Len: len(initial), Layout: layout, Mode: set.UDP.Mode, Match: PreviewQUICMatch(set), FakePayloadLen: len(set.UDP.FakePayloadData)}
	if escalated {
		q.Match = QUICMatchDomain
	}
	if off, n := quic.LocateSNIOffset(initial); off > 0 {
		q.SNIStart, q.SNIEnd = off, off+n
		if s, e, ok := locateSNI(hello); ok && e-s == n {
			q.SNI = string(hello[s:e])
		}
	}
	rec.begin(stepInitial)
	rec.real = initial
	defer func() { q.Packets, q.Truncated, rec.dropped = rec.out, rec.dropped, false }()
	q.Route = previewQUICRoute(set, q.Match)
	if q.Route != "" {
		return q
	}
	switch q.Match {
	case QUICMatchDomain, QUICMatchAddress, QUICMatchPort:
		if !previewBlocks(set) {
			break
		}
		fallthrough
	default:
		rec.record(raw)
		return q
	}
	switch q.Mode {
	case config.UDPModeFake:
		w.dropAndInjectQUIC(set, raw, previewDst)
	case config.UDPModeCoalesce:
		coalesced, ok := quic.CoalesceInitial(initial, 0)
		out := sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, 443, coalesced)
		if !ok || out == nil {
			rec.record(raw)
			break
		}
		shift := len(coalesced) - len(initial)
		q.Layout = []PreviewField{{"padding_packet", 0, shift}}
		for _, f := range layout {
			q.Layout = append(q.Layout, PreviewField{f.Name, f.Start + shift, f.End + shift})
		}
		q.Len, q.SNIStart, q.SNIEnd = len(coalesced), q.SNIStart+shift, q.SNIEnd+shift
		rec.real = coalesced
		w.sendCoalesceDecoys(set, raw, previewDst)
		rec.record(out)
		if len(rec.out) > 0 {
			rec.out[len(rec.out)-1].Step = stepCoalesced
		}
	case config.UDPModeDrop, config.UDPModeReject:
	default:
		rec.record(raw)
	}
	return q
}

func previewTakes443(filter string) bool {
	ranges := config.ParsePortRanges(filter)
	return len(ranges) == 0 || slices.ContainsFunc(ranges, func(r config.PortRange) bool { return r.Min <= 443 && 443 <= r.Max })
}

func previewListsDomains(set *config.SetConfig) bool {
	return len(set.Targets.SNIDomains) > 0 || len(set.Targets.GeoSiteCategories) > 0
}

func previewBlocks(set *config.SetConfig) bool {
	return set.Routing.Enabled && config.RoutingIsBlock(set.Routing.Mode)
}

func previewQUICRoute(set *config.SetConfig, match string) string {
	mode := set.RoutingModeOrDefault()
	switch {
	case previewBlocks(set):
		if set.DeclaresIPTargets() || match == QUICMatchDomain || match == QUICMatchPort && set.UDP.FilterQUIC == config.QUICFilterAll {
			return QUICRouteBlocked
		}
	case set.RoutesUDPByPort():
		return QUICRouteRouted
	case !set.RoutingHandsOffPackets():
	case mode == config.RoutingModeProxy:
		if set.Routing.Upstream.UDP && !set.BlocksQUIC() {
			return QUICRouteRouted
		}
		return QUICRouteRefused
	case !config.RoutingUsesTProxy(mode) && set.UDP.Mode != config.UDPModeDrop && set.UDP.Mode != config.UDPModeReject:
		return QUICRouteRouted
	}
	return ""
}

func previewQUICInitial(hello []byte) ([]byte, []PreviewField) {
	if len(hello) < 9 || len(hello)-5 >= 1<<14 {
		return nil, nil
	}
	hs := hello[5:]
	frame := []byte{0x06, 0x00, 0x40 | byte(len(hs)>>8), byte(len(hs))}
	const head = 1 + 4 + 1 + 8 + 1 + 1 + 2 + 4
	plain := append(append(frame, hs...), make([]byte, max(previewQUICSize-head-16-len(frame)-len(hs), 0))...)
	dcid := make([]byte, 8)
	_, _ = crand.Read(dcid)
	pkt, ok := quic.SealInitial(dcid, nil, 1, 0, plain)
	if !ok {
		return nil, nil
	}
	start := len(pkt) - 16 - len(plain)
	helloAt := start + len(frame)
	layout := []PreviewField{{"quic_header", 0, start}, {"crypto_frame", start, helloAt}}
	for _, f := range helloLayout(hello) {
		if f.Name != "record_header" {
			layout = append(layout, PreviewField{f.Name, f.Start + helloAt - 5, f.End + helloAt - 5})
		}
	}
	if pad := helloAt + len(hs); pad < len(pkt)-16 {
		layout = append(layout, PreviewField{"quic_padding", pad, len(pkt) - 16})
	}
	return pkt, append(layout, PreviewField{"auth_tag", len(pkt) - 16, len(pkt)})
}

func describePreviewDatagram(raw []byte, step string, at time.Duration, real []byte) PreviewPacket {
	ihl := int(raw[0]&0x0f) * 4
	p := PreviewPacket{AtUs: at.Microseconds(), Step: stepInitial, Scale: -1, TTL: int(raw[8])}
	if step == stepDatagram {
		p.Step = step
	}
	frag := binary.BigEndian.Uint16(raw[6:8])
	if off := int(frag&0x1fff) * 8; off > 0 || frag&0x2000 != 0 {
		p.Step, p.Fragment, p.FragOffset = stepFragment, true, off
		p.Seq, p.Len = off-8, len(raw)-ihl
		if off == 0 {
			p.Seq, p.Len = 0, p.Len-8
		}
		return p
	}
	if len(raw) < ihl+8 {
		return p
	}
	payload := raw[ihl+8:]
	p.Len = len(payload)
	sum := bytes.Clone(raw)
	sock.FixUDPChecksum(sum, ihl)
	p.BadSum = !bytes.Equal(sum[ihl+6:ihl+8], raw[ihl+6:ihl+8])
	if !bytes.Equal(payload, real) {
		p.Step, p.Fake = stepUDPFake, true
	}
	return p
}

func (p *Preview) describeHello(b []byte) {
	p.Layout = helloLayout(b)
	p.SNIStart, p.SNIEnd, p.SNI = 0, 0, ""
	if s, e, ok := locateSNI(b); ok {
		p.SNIStart, p.SNIEnd, p.SNI = s, e, string(b[s:e])
	}
}

func previewTCPPacket(flags byte, seq, ack uint32, opts, payload []byte) []byte {
	tcpLen := 20 + len(opts)
	pkt := make([]byte, 20+tcpLen+len(payload))
	pkt[0] = 0x45
	binary.BigEndian.PutUint16(pkt[2:4], uint16(len(pkt)))
	binary.BigEndian.PutUint16(pkt[4:6], 0x4a21)
	pkt[6] = 0x40
	pkt[8] = previewTTL
	pkt[9] = 6
	copy(pkt[12:16], previewSrc.To4())
	copy(pkt[16:20], previewDst.To4())
	tcp := pkt[20:]
	binary.BigEndian.PutUint16(tcp[0:2], 51234)
	binary.BigEndian.PutUint16(tcp[2:4], 443)
	binary.BigEndian.PutUint32(tcp[4:8], seq)
	binary.BigEndian.PutUint32(tcp[8:12], ack)
	tcp[12] = byte(tcpLen/4) << 4
	tcp[13] = flags
	binary.BigEndian.PutUint16(tcp[14:16], 502)
	copy(tcp[20:], opts)
	copy(tcp[tcpLen:], payload)
	sock.FixIPv4Checksum(pkt[:20])
	sock.FixTCPChecksum(pkt)
	return pkt
}

func previewSynPacket() []byte {
	opts := []byte{2, 4, 0x05, 0xb4, 4, 2, 8, 10, 0x10, 0, 0, 0, 0, 0, 0, 0, 1, 3, 3, 7}
	binary.BigEndian.PutUint32(opts[8:12], previewTSv)
	pkt := previewTCPPacket(0x02, previewISN-1, 0, opts, nil)
	binary.BigEndian.PutUint16(pkt[34:36], 64240)
	sock.FixTCPChecksum(pkt)
	return pkt
}

func previewDataPacket(payload []byte) []byte {
	opts := []byte{1, 1, 8, 10, 0, 0, 0, 0, 0x2a, 0x2a, 0x2a, 0x2a}
	binary.BigEndian.PutUint32(opts[4:8], previewTSv+40)
	return previewTCPPacket(0x18, previewISN, 0x7700_0001, opts, payload)
}

func previewFlags(f byte) []string {
	names := []struct {
		bit  byte
		name string
	}{{0x02, "SYN"}, {0x10, "ACK"}, {0x08, "PSH"}, {0x01, "FIN"}, {0x04, "RST"}, {0x20, "URG"}}
	var out []string
	for _, n := range names {
		if f&n.bit != 0 {
			out = append(out, n.name)
		}
	}
	return out
}

func describePreviewPacket(raw []byte, step string, at time.Duration, real []byte) PreviewPacket {
	p := PreviewPacket{AtUs: at.Microseconds(), Step: step, Scale: -1}
	if len(raw) < 20 || raw[0]>>4 != IPv4 {
		return p
	}
	if raw[9] == 17 {
		return describePreviewDatagram(raw, step, at, real)
	}
	ihl := int(raw[0]&0x0f) * 4
	p.TTL = int(raw[8])
	frag := binary.BigEndian.Uint16(raw[6:8])
	more := frag&0x2000 != 0
	if off := int(frag&0x1fff) * 8; off > 0 {
		p.Fragment, p.FragOffset = true, off
		p.Seq = off - previewTCPh
		p.Len = len(raw) - ihl
		p.Fake = p.TTL != previewTTL
		if !p.Fake && strings.HasPrefix(step, stepSplit) {
			p.Step = stepSegment
		}
		return p
	}
	p.Fragment = more
	tcp := raw[ihl:]
	if len(tcp) < 20 {
		return p
	}
	doff := min(int(tcp[12]>>4)*4, len(tcp))
	p.Seq = int(int32(binary.BigEndian.Uint32(tcp[4:8]) - previewISN))
	p.Flags = previewFlags(tcp[13])
	p.Window = int(binary.BigEndian.Uint16(tcp[14:16]))
	p.BadSum = !more && !sock.TCPChecksumValid(raw)
	payload := tcp[doff:]
	p.Len = len(payload)
	for i := 20; i < doff; {
		kind := tcp[i]
		if kind == 0 {
			break
		}
		if kind == 1 {
			i++
			continue
		}
		if i+1 >= doff || tcp[i+1] < 2 {
			break
		}
		switch kind {
		case 3:
			p.Scale = int(tcp[i+2])
		case 4:
			p.SACK = true
		case 8:
			if i+6 <= doff {
				base := previewTSv
				if tcp[13]&0x02 == 0 {
					base += 40
				}
				p.TSDelta = int64(int32(binary.BigEndian.Uint32(tcp[i+2:i+6]) - base))
			}
		case 19:
			p.MD5 = true
		}
		i += int(tcp[i+1])
	}

	switch {
	case step == stepSyn, step == stepHello:
	case strings.HasPrefix(step, stepSplit):
		switch {
		case tcp[13]&0x20 != 0:
			p.Step, p.Fake = stepOOB, true
		case p.TTL != previewTTL && p.BadSum:
			p.Step, p.Fake = stepShadow, true
		case p.TTL != previewTTL || p.BadSum:
			p.Step, p.Fake = stepDecoy, true
		default:
			p.Step = stepSegment
			p.Overlap = previewOverlap(payload, p.Seq, real)
		}
	default:
		p.Fake = true
	}
	if p.Fake && startsClientHelloRecord(payload) {
		p.Layout = helloLayout(payload)
		if s, e, ok := locateSNI(payload); ok {
			p.SNI, p.SNIStart = string(payload[s:e]), s
		}
	}
	return p
}

func previewOverlap(payload []byte, seq int, real []byte) int {
	j := len(payload) - 1
	for j >= 0 && seq+j >= 0 && seq+j < len(real) && payload[j] == real[seq+j] {
		j--
	}
	return j + 1
}

var tlsExtensionNames = map[uint16]string{
	0: "server_name", 5: "status_request", 10: "supported_groups", 11: "ec_point_formats",
	13: "signature_algorithms", 16: "alpn", 18: "signed_certificate_timestamp", 21: "padding",
	23: "extended_master_secret", 27: "compress_certificate", 35: "session_ticket", 41: "pre_shared_key",
	43: "supported_versions", 45: "psk_key_exchange_modes", 51: "key_share", 17513: "application_settings",
	65037: "encrypted_client_hello", 65281: "renegotiation_info",
}

func helloLayout(b []byte) []PreviewField {
	if len(b) < 9 || b[0] != 0x16 {
		return nil
	}
	out := []PreviewField{{"record_header", 0, 5}, {"handshake_header", 5, 9}}
	s := cryptobyte.String(b[9:])
	pos := func() int { return len(b) - len(s) }
	field := func(name string, read func() bool) bool {
		start := pos()
		if !read() {
			return false
		}
		out = append(out, PreviewField{name, start, pos()})
		return true
	}
	var skip cryptobyte.String
	if !field("version", func() bool { return s.Skip(2) }) ||
		!field("random", func() bool { return s.Skip(32) }) ||
		!field("session_id", func() bool { return s.ReadUint8LengthPrefixed(&skip) }) ||
		!field("cipher_suites", func() bool { return s.ReadUint16LengthPrefixed(&skip) }) ||
		!field("compression", func() bool { return s.ReadUint8LengthPrefixed(&skip) }) {
		return out
	}
	var extLen uint16
	if !field("extensions_length", func() bool { return s.ReadUint16(&extLen) }) {
		return out
	}
	extStart := pos()
	exts := cryptobyte.String(b[extStart:min(len(b), extStart+int(extLen))])
	total := len(exts)
	for len(exts) > 0 {
		at := extStart + total - len(exts)
		var typ uint16
		var body cryptobyte.String
		if !exts.ReadUint16(&typ) || !exts.ReadUint16LengthPrefixed(&body) {
			break
		}
		name, ok := tlsExtensionNames[typ]
		if !ok {
			name = "extension"
			if typ&0x0f0f == 0x0a0a {
				name = "grease"
			}
		}
		out = append(out, PreviewField{name, at, extStart + total - len(exts)})
	}
	return out
}
