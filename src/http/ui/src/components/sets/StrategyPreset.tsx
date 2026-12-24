import { Box } from "@mui/material";
import { useTranslation } from "react-i18next";
import { B4Select } from "@b4.elements";
import type { B4SetConfig } from "@models/config";
import { STRATEGY_PRESETS, presetOf } from "@models/strategyPresets";

const OWN = "own";

interface StrategyPresetProps {
  config: B4SetConfig;
  own?: B4SetConfig;
  onPick: (from: B4SetConfig) => void;
}

export const StrategyPreset = ({ config, own, onPick }: StrategyPresetProps) => {
  const { t } = useTranslation();
  const current = presetOf(config) ?? OWN;
  const routed = !!config.routing?.enabled;
  const windowTaken = routed || !!config.tcp.wssize_reuse?.enabled;
  const options = [
    ...(current === OWN || own ? [{ value: OWN, label: t("sets.preset.own"), note: t("sets.preset.ownNote") }] : []),
    ...STRATEGY_PRESETS.map(({ key, set }) => {
      const disabled = windowTaken && !!set.tcp.wssize?.enabled;
      return {
        value: key,
        label: t(`sets.preset.name.${key}`),
        note: disabled && routed ? t("sets.tcp.general.wssizeConflict") : t(`sets.preset.note.${key}`),
        disabled,
      };
    }),
  ];
  return (
    <Box sx={{ flex: { xs: "1 1 100%", md: "0 1 380px" }, order: { xs: 1, md: 0 } }}>
      <B4Select
        label={t("sets.preset.label")}
        value={current}
        options={options}
        info={t("sets.preset.info")}
        learnMore="sets/strategy#presets"
        onChange={(e) => {
          const from = STRATEGY_PRESETS.find(({ key }) => key === e.target.value)?.set ?? own;
          if (from) onPick(from);
        }}
      />
    </Box>
  );
};
