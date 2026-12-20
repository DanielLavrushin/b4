set -eu
[ -z "${LAB_PROVISION_ARGS:-}" ] || set -- $LAB_PROVISION_ARGS "$@"

ROOT=/mikrotik
HIDDEN=/root/hidden-modules
IMAGE_REPO=wiktorbgu/b4-mikrotik
IMAGE_DIGEST=sha256:9f7db6bb07e868ec974e91b0eda490b7c3f7049b6849b17e18c4a67121def25f
ROUTEROS_MODULES="ebt_802_3 ebtable_filter ebtable_nat ebtables ebt_arp ebt_arpreply ebt_dnat ebt_ip ebt_ip6
ebt_limit ebt_mark ebt_mark_m ebt_pkttype ebt_redirect ebt_snat ebt_snif ebt_stp ebt_ulog ebt_vlan
ip6table_filter ip6table_mangle ip6table_nat ip6table_raw ip6_tables ip6t_eui64 ip6t_ipv6header
ip6t_NPT ip6t_REJECT iptable_filter iptable_mangle iptable_nat iptable_raw ip_tables ipt_psd
ipt_REJECT ipt_SAME ipt_snif ipt_TARPIT ipt_ulog nf_conntrack_ftp nf_conntrack_h323
nf_conntrack_ipv4 nf_conntrack_ipv6 nf_conntrack_irc nf_conntrack_netlink nf_conntrack_pptp
nf_conntrack_rtsp nf_conntrack_sip nf_conntrack_tftp nf_defrag_ipv4 nf_nat nf_nat_ftp nf_nat_h323
nf_nat_irc nf_nat_pptp nf_nat_rtsp nf_nat_sip nf_nat_tftp nfnetlink nf_reject_ipv4 nf_reject_ipv6
x_tables xt_addrtype xt_connbytes xt_connmark xt_conntrack xt_CT xt_dscp xt_DSCP xt_ein
xt_hashlimit xt_helper xt_hl xt_HL xt_layer7 xt_length xt_mac xt_mark xt_MASQUERADE xt_misc
xt_multiport xt_nat xt_NETMAP xt_physdev xt_policy xt_realm xt_REDIRECT xt_statistic xt_string
xt_tcpmss xt_TCPMSS xt_tcpudp xt_tls"
ROUTEROS_BUILTIN="nf_conntrack nf_defrag_ipv6"
ROUTEROS_ABSENT="ip_set xt_set xt_TPROXY nf_tproxy_ipv4 xt_socket nf_tables nfnetlink_queue xt_NFQUEUE xt_NFLOG nfnetlink_log xt_comment xt_limit xt_iprange xt_owner xt_state"
KEEP_ALL=0
for a in "$@"; do
	[ "$a" = keep-all ] && KEEP_ALL=1
done
KERNEL="$(uname -r)"
export DEBIAN_FRONTEND=noninteractive

cloud-init status --wait > /dev/null 2>&1 || true
systemctl disable --now unattended-upgrades.service apt-daily.timer apt-daily-upgrade.timer > /dev/null 2>&1 || true
systemctl stop apt-daily.service apt-daily-upgrade.service > /dev/null 2>&1 || true
dpkg-query -W -f '${db:Status-Abbrev} ${Package}\n' 'linux-*' 2> /dev/null | awk '$1 == "ii" { print $2 }' | xargs -r apt-mark hold > /dev/null

python3 /root/lab-files/routeros-arm32-image.py "$IMAGE_REPO" "$IMAGE_DIGEST" "$ROOT"
for d in proc sys dev tmp run lab; do
	mkdir -p "$ROOT/$d"
done
cp /etc/resolv.conf "$ROOT/etc/resolv.conf"

routeros_has() {
	for kept in $ROUTEROS_MODULES $ROUTEROS_BUILTIN; do
		[ "$kept" = "$1" ] && return 0
	done
	return 1
}

mkdir -p "$HIDDEN"
: > /etc/modules-load.d/routeros-arm32.conf
for f in $(find "/lib/modules/$KERNEL/kernel/net/netfilter" "/lib/modules/$KERNEL/kernel/net/ipv4/netfilter" \
	"/lib/modules/$KERNEL/kernel/net/ipv6/netfilter" "/lib/modules/$KERNEL/kernel/net/bridge/netfilter" -name '*.ko'); do
	m="$(basename "$f" .ko)"
	if [ "$KEEP_ALL" = 1 ] || routeros_has "$m"; then
		echo "$m" >> /etc/modules-load.d/routeros-arm32.conf
	else
		modprobe -r "$m" 2> /dev/null || true
		mv "$f" "$HIDDEN/"
	fi
done
depmod -a
for m in $ROUTEROS_ABSENT; do
	if [ "$KEEP_ALL" = 1 ]; then
		modprobe "$m" || {
			echo "routeros-arm32.provision.sh: the control keeps every module, but $m does not load" >&2
			exit 1
		}
	elif modprobe -n "$m" 2> /dev/null; then
		echo "routeros-arm32.provision.sh: the module $m is still loadable, but RouterOS ARM has no such module" >&2
		exit 1
	elif [ -d "/sys/module/$m" ]; then
		echo "routeros-arm32.provision.sh: the module $m is still loaded, but RouterOS ARM has no such module; restart the guest (lab down, lab up)" >&2
		exit 1
	fi
done
sort -u -o /etc/modules-load.d/routeros-arm32.conf /etc/modules-load.d/routeros-arm32.conf
xargs -r -n 1 modprobe < /etc/modules-load.d/routeros-arm32.conf 2> /dev/null || true

chroot "$ROOT" /usr/sbin/iptables -V
chroot "$ROOT" /usr/sbin/ipset -v | head -1
chroot "$ROOT" /sbin/ip -V
chroot "$ROOT" /bin/b4 -v | head -1
echo "routeros-arm32.provision.sh: $(wc -l < /etc/modules-load.d/routeros-arm32.conf) netfilter modules load at boot, $(ls "$HIDDEN" | wc -l) are hidden"
