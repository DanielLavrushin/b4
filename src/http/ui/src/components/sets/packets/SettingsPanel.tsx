import type { ReactNode } from "react";
import { Box, Button, Grid, IconButton, Stack, Typography } from "@mui/material";
import { useTranslation } from "react-i18next";
import { B4FormHeader } from "@b4.elements";
import { CloseIcon } from "@b4.icons";
import { colors } from "@design";
import type { B4SetConfig } from "@models/config";
import { ComboSettings } from "../frags/Combo";
import { DisorderSettings } from "../frags/Disorder";
import { TcpIpSettings } from "../frags/TcpIp";
import {
  DesyncFields,
  FakePayloadFields,
  FakeSniFields,
  FakeTtlField,
  MutationFields,
  PostDesyncField,
  SynFakeFields,
  WindowFields,
} from "../tcp/TcpFaking";
import {
  DropSackField,
  DuplicateFields,
  SegDelayField,
  TcpPortFilterField,
  WssizeFields,
} from "../tcp/TcpGeneral";
import {
  MethodField,
  OobFields,
  PoolField,
  ReverseOrderField,
  TlsRecordFields,
} from "../tcp/TcpSplitting";
import { UdpSettings } from "../Udp";
import type { CallsSession } from "../udpL7";
import { keyboardClick, type PanelSection } from "./panelModel";

interface SettingsPanelProps {
  title: string;
  sections: PanelSection[];
  strategy: string;
  config: B4SetConfig;
  queueMode?: string;
  skipSetup?: boolean;
  queueMark?: number;
  callsSession: CallsSession;
  onCallsSessionChange: (session: CallsSession) => void;
  onChange: (
    field: string,
    value: string | number | boolean | string[] | number[] | undefined,
  ) => void;
  onEditor: () => void;
  onClose: (keyboard: boolean) => void;
}

const Items = ({ children }: { children: ReactNode }) => (
  <Grid container spacing={2}>
    {children}
  </Grid>
);

const Section = ({
  section,
  strategy,
  config,
  queueMode,
  skipSetup,
  queueMark,
  callsSession,
  onCallsSessionChange,
  onChange,
}: Omit<SettingsPanelProps, "title" | "sections" | "onEditor" | "onClose"> & {
  section: PanelSection;
}) => {
  const { t } = useTranslation();
  const fields = { config, onChange };
  const udp = { ...fields, callsSession, onCallsSessionChange };
  switch (section) {
    case "fakeSni":
      return <FakeSniFields {...fields} />;
    case "synFake":
      return <SynFakeFields {...fields} />;
    case "desync":
      return <DesyncFields {...fields} />;
    case "postDesync":
      return <PostDesyncField {...fields} />;
    case "window":
      return <WindowFields {...fields} />;
    case "fakePayload":
      return (
        <Items>
          <B4FormHeader label={t("sets.faking.fakeSni.payloadSection")} />
          <FakePayloadFields {...fields} disabled={false} lengthMode={false} />
        </Items>
      );
    case "fakeTtl":
      return (
        <Items>
          <FakeTtlField {...fields} />
        </Items>
      );
    case "segDelay":
      return (
        <Items>
          <SegDelayField {...fields} />
        </Items>
      );
    case "reverseOrder":
      return (
        <Items>
          <ReverseOrderField {...fields} />
        </Items>
      );
    case "tlsCut":
      return (
        <Items>
          <TlsRecordFields {...fields} />
        </Items>
      );
    case "oobCut":
      return (
        <Items>
          <OobFields {...fields} />
        </Items>
      );
    case "tcpIpCuts":
      return (
        <Items>
          <TcpIpSettings {...fields} bare strategy={strategy} />
        </Items>
      );
    case "comboCuts":
    case "comboDecoy":
    case "comboOrder":
    case "comboTiming":
    case "comboFakes":
      return (
        <Items>
          <ComboSettings {...fields} parts={[COMBO_PART[section]]} />
        </Items>
      );
    case "disorderCuts":
    case "disorderOrder":
    case "disorderTiming":
    case "disorderFakes":
      return (
        <Items>
          <DisorderSettings {...fields} parts={[DISORDER_PART[section]]} />
        </Items>
      );
    case "udpFake":
      return (
        <Items>
          <UdpSettings {...udp} parts={["fake"]} />
        </Items>
      );
    case "udpDelay":
      return (
        <Items>
          <UdpSettings {...udp} parts={["delay"]} />
        </Items>
      );
    case "udpOrder":
      return (
        <Items>
          <UdpSettings {...udp} parts={["order"]} />
        </Items>
      );
    case "duplicate":
      return (
        <Items>
          <DuplicateFields {...fields} />
        </Items>
      );
    case "dropSack":
      return (
        <Items>
          <DropSackField {...fields} />
        </Items>
      );
    case "wssize":
      return (
        <Items>
          <B4FormHeader label={t("sets.tcp.general.wssize")} />
          <WssizeFields {...fields} queueMode={queueMode} skipSetup={skipSetup} queueMark={queueMark} />
        </Items>
      );
    case "method":
      return (
        <Items>
          <MethodField {...fields} />
          <PoolField {...fields} />
        </Items>
      );
    case "mutation":
      return (
        <Stack spacing={2}>
          <Items>
            <B4FormHeader label={t("sets.faking.mutation.title")} />
          </Items>
          <MutationFields {...fields} />
        </Stack>
      );
    case "tcpPorts":
      return (
        <Items>
          <TcpPortFilterField {...fields} />
        </Items>
      );
    case "udpMode":
    case "udpPorts":
    case "udpCalls":
    case "udpMatching":
      return (
        <Items>
          <UdpSettings {...udp} parts={[UDP_PART[section]]} />
        </Items>
      );
  }
};

const UDP_PART = {
  udpMode: "mode",
  udpPorts: "ports",
  udpCalls: "calls",
  udpMatching: "matching",
} as const;

const COMBO_PART = {
  comboCuts: "cuts",
  comboDecoy: "decoy",
  comboOrder: "order",
  comboTiming: "timing",
  comboFakes: "fakes",
} as const;

const DISORDER_PART = {
  disorderCuts: "cuts",
  disorderOrder: "order",
  disorderTiming: "timing",
  disorderFakes: "fakes",
} as const;

export const SettingsPanel = ({
  title,
  sections,
  onEditor,
  onClose,
  ...rest
}: SettingsPanelProps) => {
  const { t } = useTranslation();
  return (
    <Box
      sx={{
        p: 2,
        bgcolor: colors.background.paper,
        border: `1px solid ${colors.border.default}`,
        borderRadius: 1,
        "& .MuiGrid-root": { width: "100%" },
      }}
    >
      <Stack
        direction="row"
        spacing={1}
        sx={{ alignItems: "center", mb: 2 }}
      >
        <Typography
          variant="subtitle1"
          sx={{ flex: 1, minWidth: 0, fontWeight: 600 }}
        >
          {title}
        </Typography>
        <Button size="small" onClick={onEditor}>
          {t("sets.packets.panel.allSettings")}
        </Button>
        <IconButton
          size="small"
          aria-label={t("core.close")}
          onClick={(e) => onClose(keyboardClick(e.nativeEvent))}
        >
          <CloseIcon fontSize="small" />
        </IconButton>
      </Stack>
      <Stack spacing={2}>
        {sections.map((s) => (
          <Section key={s} section={s} {...rest} />
        ))}
      </Stack>
    </Box>
  );
};
