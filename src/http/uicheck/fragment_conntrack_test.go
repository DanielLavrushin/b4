package uicheck

import (
	"strings"
	"testing"
)

func TestFragmentSettingsTellThatARouterWithNATUndoesThem(t *testing.T) {
	for file, section := range map[string]string{udpFile: "udp", "components/sets/routing/DnsRedirect.tsx": "dns"} {
		field := jsxElement(t, readUI(t, file), "B4Select", `path="`+section+`.fragment_order"`)
		if !strings.Contains(field, `info={t("sets.`+section+`.fragmentOrderInfo")}`) {
			t.Errorf("%s: the Fragment Order select has no info text", file)
		}
	}
	for locale, words := range map[string]string{"en.json": "on a router with nat", "ru.json": "на роутере с nat"} {
		doc := loadLocale(t, locale)
		for _, key := range []string{"sets.udp.fragmentOrderInfo", "sets.dns.fragmentOrderInfo", "sets.tcp.splitting.methodIpInfo", "sets.tcp.splitting.reverseOrderInfo", "sets.packets.note.ipFragments"} {
			for _, text := range requireKey(t, doc, locale, key) {
				if !strings.Contains(strings.ToLower(text), words) {
					t.Errorf("%s %s does not say what a router with NAT does to the fragments: %s", locale, key, text)
				}
			}
		}
	}
}
