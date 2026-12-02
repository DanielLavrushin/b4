import { Box } from "@mui/material";
import { IpIcon } from "@b4.icons";
import { useTranslation } from "react-i18next";
import { ManualEntryPanel } from "./ManualEntryPanel";
import { isSourceIp, splitSourceIpInput } from "./sourceIpInput";

interface SourceIpsProps {
  items: string[];
  onChange: (items: string[]) => void;
}

export const SourceIps = ({ items, onChange }: SourceIpsProps) => {
  const { t } = useTranslation();
  return (
    <Box sx={{ mb: 3 }}>
      <ManualEntryPanel
        icon={<IpIcon />}
        title={t("sets.targets.sourceIpsTitle")}
        description={t("sets.targets.sourceIpsDesc")}
        info={t("sets.targets.sourceIpsInfo")}
        learnMore="sets/targets#source-ips"
        aiTopic="targets.source_ips"
        inputLabel={t("sets.targets.sourceIpsTitle")}
        inputHelper={t("sets.targets.sourceIpsHelper")}
        inputPlaceholder="192.168.88.0/24, 10.10.10.20-10.10.10.50, 2001:db8::/64"
        activeTitle={t("sets.targets.sourceIpsActive")}
        emptyMessage={t("sets.targets.sourceIpsEmpty")}
        items={items}
        split={splitSourceIpInput}
        validate={(entry) => isSourceIp(entry) ? null : t("errors.invalid_source_ip", { value: entry })}
        onItemsChange={onChange}
      />
    </Box>
  );
};
