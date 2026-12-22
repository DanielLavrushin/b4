package ai

import "testing"

func TestReverseOrderTopicLeavesQUICAndDNSToTheirOwnOrder(t *testing.T) {
	checkTopicWording(t, "fragmentation.reverse_order",
		[]string{"It does not order UDP fragments", "follow udp.fragment_order", "follow dns.fragment_order", "false gives 'end_first' where they apply, true 'start_first'", "true sends the middle piece, then the head, then the tail", "so true sends tail, fake, head", "IP fragments of the ip strategy by fragment offset"},
		[]string{"forces them to give up", "in the opposite direction on IPv4 and IPv6 alike", "IP fragments (ip, QUIC, DNS)", "this flag swaps the pair"})
	checkTopicWording(t, "udp.fragment_order",
		[]string{"'end_first' when udp.mode is 'fake' and fragmentation.reverse_order is false, otherwise 'start_first'", "independent of fragmentation.reverse_order", "leave the key out when its value equals that derived order"},
		nil)
	checkTopicWording(t, "dns.fragment_order",
		[]string{"'end_first' when dns.fragment_query is true and fragmentation.reverse_order is false, otherwise 'start_first'", "independent of fragmentation.reverse_order", "sends the tail fragment first whatever this setting says"},
		nil)
	checkTopicWording(t, "dns.fragment_query",
		[]string{"Which of the two fragments leaves first is dns.fragment_order"},
		[]string{"setting fragmentation.reverse_order false is what produces tail-first sending", "That flag is set-wide rather than DNS-local"})
	for _, key := range []string{"udp.fragment_order", "dns.fragment_order", "dns.fragment_query", "udp.seg2delay", "tcp.seg2delay", "fragmentation.reverse_order", "fragmentation.strategy", "fragmentation.middle_sni"} {
		checkTopicWording(t, key, []string{"connection tracking is active", "again"}, nil)
	}
	checkTopicWording(t, "fragmentation.sni_position",
		[]string{"tcp cuts after the first byte and ip sends the packet whole", "ip makes a single cut"},
		[]string{"falls back to a small built-in position"})
	checkTopicWording(t, "fragmentation.middle_sni",
		[]string{"tcp adds this cut to fragmentation.sni_position, ip uses it instead of that position"},
		[]string{"plain tcp/ip splits"})
}
