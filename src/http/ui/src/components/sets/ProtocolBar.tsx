import type { ReactNode } from "react";
import { Stack, ToggleButton, ToggleButtonGroup } from "@mui/material";
import { useTranslation } from "react-i18next";
import { ChangeDot } from "@common/B4Tabs";
import { useChangedFields } from "@context/ChangedFieldsContext";
import { PROTOCOL_GROUPS, touches, type Protocol, type ProtocolView } from "./editorTabs";

export const SETTINGS_VIEW_ID = "set-view-settings";

interface ProtocolBarProps {
  protocol: Protocol;
  view: ProtocolView;
  onProtocol: (protocol: Protocol) => void;
  onView: (view: ProtocolView) => void;
  children?: ReactNode;
}

export const ProtocolBar = ({ protocol, view, onProtocol, onView, children }: ProtocolBarProps) => {
  const { t } = useTranslation();
  const { changedPaths } = useChangedFields();
  return (
    <Stack
      direction="row"
      useFlexGap
      spacing={1}
      sx={{ flexWrap: "wrap", justifyContent: "space-between" }}
    >
      <ToggleButtonGroup
        size="small"
        exclusive
        value={protocol}
        onChange={(_, next: Protocol | null) => next && onProtocol(next)}
        aria-label={t("sets.packets.protocol")}
      >
        {PROTOCOL_GROUPS.map(({ key, labelKey, prefixes }) => (
          <ToggleButton key={key} value={key} sx={{ gap: 1 }}>
            {t(labelKey)}
            {touches(changedPaths, prefixes) && <ChangeDot color={key === protocol ? "currentColor" : undefined} />}
          </ToggleButton>
        ))}
      </ToggleButtonGroup>
      {children}
      <ToggleButtonGroup
        size="small"
        exclusive
        value={view}
        onChange={(_, next: ProtocolView | null) => next && onView(next)}
        aria-label={t("sets.editor.view")}
      >
        <ToggleButton value="drawing">{t("sets.editor.viewDrawing")}</ToggleButton>
        <ToggleButton id={SETTINGS_VIEW_ID} value="settings">
          {t("sets.packets.panel.allSettings")}
        </ToggleButton>
      </ToggleButtonGroup>
    </Stack>
  );
};
