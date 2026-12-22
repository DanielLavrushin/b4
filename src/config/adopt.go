package config

import "slices"

func (s *SetConfig) AdoptStrategy(from *SetConfig) {
	if s == nil || from == nil {
		return
	}
	followsUDP, followsDNS := s.FragmentOrdersFollowReverseOrder()

	tcp := from.TCP
	tcp.WSSizeReuse = s.TCP.WSSizeReuse
	if s.TCP.WSSizeReuse.Enabled {
		tcp.WSSize = s.TCP.WSSize
	}
	tcp.Win.Values = slices.Clone(from.TCP.Win.Values)
	tcp.DPortFilter = s.TCP.DPortFilter
	tcp.RSTProtection = s.TCP.RSTProtection
	if !from.TCP.IPBlockDetect.Enabled || s.TCP.IPBlockDetect.Collects() {
		tcp.IPBlockDetect = s.TCP.IPBlockDetect
	}
	s.TCP = tcp

	frag := from.Fragmentation
	frag.StrategyPool = slices.Clone(from.Fragmentation.StrategyPool)
	frag.SeqOverlapPattern = slices.Clone(from.Fragmentation.SeqOverlapPattern)
	frag.SeqOverlapBytes = slices.Clone(from.Fragmentation.SeqOverlapBytes)
	s.Fragmentation = frag

	faking := from.Faking
	faking.PayloadData = slices.Clone(from.Faking.PayloadData)
	faking.TLSMod = slices.Clone(from.Faking.TLSMod)
	faking.SNIMutation.FakeSNIs = slices.Clone(from.Faking.SNIMutation.FakeSNIs)
	s.Faking = faking

	stripECH := s.DNS.StripECH || from.DNS.StripECH
	stripAAAA := s.DNS.StripAAAA
	if from.DNS.Enabled {
		pins, strict, upstreams := s.DNS.Pins, s.DNS.Strict, s.DNS.Upstreams
		if !s.DNS.Enabled {
			upstreams = nil
		}
		s.DNS = from.DNS
		s.DNS.Pins, s.DNS.Strict, s.DNS.Upstreams = pins, strict, upstreams
	}
	s.DNS.StripECH = stripECH
	s.DNS.StripAAAA = stripAAAA
	s.setImpliedFragmentOrders(followsUDP, followsDNS && !from.DNS.Enabled)
}
