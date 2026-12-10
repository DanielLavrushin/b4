import { useEffect, useState } from "react";
import {
  B4Section,
  B4Tab,
  B4TabPanel,
  B4Tabs,
  IfaceDetails,
} from "@b4.elements";
import { DnsIcon, RoutingIcon } from "@b4.icons";
import { B4SetConfig } from "@models/config";
import { DscpEnvironment } from "@utils";
import { useTranslation } from "react-i18next";
import { useChangedFields } from "@context/ChangedFieldsContext";
import { DnsRedirect } from "./routing/DnsRedirect";
import { TrafficRouting } from "./routing/TrafficRouting";

enum ROUTING_TABS {
  DNS = 0,
  ROUTING,
}

const ROUTING_SUB_INDEX: Record<string, number> = {
  dns: 0,
  traffic: 1,
};
export const ROUTING_SUB_TABS: { labelKey: string; prefixes: string[] }[] = [
  { labelKey: "sets.dns.sectionTitle", prefixes: ["dns"] },
  { labelKey: "sets.routing.trafficRouting", prefixes: ["routing", "dscp"] },
];

interface RoutingSettingsProps {
  initialSub?: string;
  set: B4SetConfig;
  ipv6: boolean;
  availableIfaces: string[];
  ifaceDetails?: IfaceDetails;
  tunnelIfaces?: string[];
  encapsulatedIfaces?: string[];
  dscp: DscpEnvironment;
  escalationTarget?: boolean;
  onChange: (
    field: string,
    value:
      | string
      | number
      | boolean
      | string[]
      | number[]
      | Record<string, string[]>
      | null
      | undefined,
  ) => void;
}

export const RoutingSettings = ({
  initialSub,
  set,
  ipv6,
  availableIfaces,
  ifaceDetails,
  tunnelIfaces,
  encapsulatedIfaces,
  dscp,
  escalationTarget,
  onChange,
}: RoutingSettingsProps) => {
  const { t } = useTranslation();
  const [activeTab, setActiveTab] = useState<ROUTING_TABS>(
    (ROUTING_SUB_INDEX[initialSub ?? ""] ?? ROUTING_TABS.DNS),
  );

  useEffect(() => {
    const index = ROUTING_SUB_INDEX[initialSub ?? ""];
    if (index !== undefined) setActiveTab(index);
  }, [initialSub]);
  const { changedPaths } = useChangedFields();
  const hasSubChanges = (prefixes: string[]): boolean =>
    prefixes.some((prefix) => {
      for (const path of changedPaths) {
        if (path === prefix || path.startsWith(`${prefix}.`)) return true;
      }
      return false;
    });

  return (
    <B4Section
      title={t("sets.routing.sectionTitle")}
      description={t("sets.routing.sectionDescription")}
      icon={<RoutingIcon />}
      learnMore="sets/routing"
    >
      <B4Tabs
        value={activeTab}
        onChange={(_, v: number) => {
          setActiveTab(v);
        }}
      >
        <B4Tab icon={<DnsIcon />} label={t("sets.dns.sectionTitle")} inline hasChanges={hasSubChanges(ROUTING_SUB_TABS[0].prefixes)} />
        <B4Tab
          icon={<RoutingIcon />}
          label={t("sets.routing.trafficRouting")}
          inline
          hasChanges={hasSubChanges(ROUTING_SUB_TABS[1].prefixes)}
        />
      </B4Tabs>

      <B4TabPanel value={activeTab} index={ROUTING_TABS.DNS} idPrefix="routing-tab">
        <DnsRedirect config={set} ipv6={ipv6} onChange={onChange} />
      </B4TabPanel>

      <B4TabPanel value={activeTab} index={ROUTING_TABS.ROUTING} idPrefix="routing-tab">
        <TrafficRouting
          ipv6={ipv6}
          config={set}
          availableIfaces={availableIfaces}
          ifaceDetails={ifaceDetails}
          tunnelIfaces={tunnelIfaces}
          encapsulatedIfaces={encapsulatedIfaces}
          dscp={dscp}
          escalationTarget={escalationTarget}
          onChange={onChange}
        />
      </B4TabPanel>
    </B4Section>
  );
};
