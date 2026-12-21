package config

import (
	"bytes"
	"encoding/json"
)

func ImpliedFragmentOrder(applies, reverseOrder bool) string {
	if applies && !reverseOrder {
		return FragmentOrderEndFirst
	}
	return FragmentOrderStartFirst
}

func validFragmentOrder(order string) bool {
	return order == FragmentOrderStartFirst || order == FragmentOrderEndFirst
}

func (s *SetConfig) impliedFragmentOrders() (udp, dns string) {
	return ImpliedFragmentOrder(NormalizeUDPMode(s.UDP.Mode) == UDPModeFake, s.Fragmentation.ReverseOrder),
		ImpliedFragmentOrder(s.DNS.FragmentQuery, s.Fragmentation.ReverseOrder)
}

func (s *SetConfig) effectiveFragmentOrders() (udp, dns string) {
	impliedUDP, impliedDNS := s.impliedFragmentOrders()
	udp, dns = s.UDP.FragmentOrder, s.DNS.FragmentOrder
	if !validFragmentOrder(udp) {
		udp = impliedUDP
	}
	if !validFragmentOrder(dns) {
		dns = impliedDNS
	}
	return udp, dns
}

func (s *SetConfig) QUICFragmentsHeadFirst() bool {
	udp, _ := s.effectiveFragmentOrders()
	return udp == FragmentOrderStartFirst
}

func (s *SetConfig) DNSFragmentsHeadFirst() bool {
	_, dns := s.effectiveFragmentOrders()
	return dns == FragmentOrderStartFirst
}

func (s *SetConfig) FragmentOrdersFollowReverseOrder() (udp, dns bool) {
	impliedUDP, impliedDNS := s.impliedFragmentOrders()
	return s.UDP.FragmentOrder == impliedUDP, s.DNS.FragmentOrder == impliedDNS
}

func (s *SetConfig) setImpliedFragmentOrders(udp, dns bool) {
	impliedUDP, impliedDNS := s.impliedFragmentOrders()
	if udp {
		s.UDP.FragmentOrder = impliedUDP
	}
	if dns {
		s.DNS.FragmentOrder = impliedDNS
	}
}

func (s *SetConfig) normalizeFragmentOrders() {
	s.UDP.FragmentOrder, s.DNS.FragmentOrder = s.effectiveFragmentOrders()
}

func (s *SetConfig) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type plain SetConfig
	s.UDP.FragmentOrder, s.DNS.FragmentOrder = "", ""
	if err := json.Unmarshal(data, (*plain)(s)); err != nil {
		return err
	}
	s.setImpliedFragmentOrders(s.UDP.FragmentOrder == "", s.DNS.FragmentOrder == "")
	return nil
}
