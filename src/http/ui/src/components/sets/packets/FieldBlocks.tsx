import { Box, Tooltip } from "@mui/material";
import { alpha } from "@mui/material/styles";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { colors, facets, fonts } from "@design";
import type { PreviewField } from "@models/setPreview";
import { measureText } from "@common/charts/measure";
import { mapBlocks, NAME_BLOCK, type ByteScale, type LabelRoom, type NameBytes } from "./previewModel";

const FIELD_KEYS = new Set([
  "header",
  "random",
  "session_id",
  "cipher_suites",
  "compression",
  "extensions_length",
  "extension",
  "quic_header",
  "crypto_frame",
  "quic_padding",
  "auth_tag",
  "padding_packet",
  "payload",
  "stun_type",
  "stun_length",
  "magic_cookie",
  "transaction_id",
  "discord_type",
  "discord_length",
  "ssrc",
  "address",
  "port",
]);

const LABEL_PX = 10;
const LABEL_PAD_PX = 8;

const labelPx = (label: string) => measureText(label, LABEL_PX) + LABEL_PAD_PX;

const lettersPx = (text: string) => measureText("0", LABEL_PX) * text.length;

const fieldName = (name: string, t: TFunction) => {
  if (name === NAME_BLOCK) return "SNI";
  return FIELD_KEYS.has(name) ? t(`sets.packets.field.${name}`) : name;
};

export function useLabelRoom(name: NameBytes | undefined, width: number): LabelRoom {
  const { t } = useTranslation();
  return {
    width,
    need: (b, short) => {
      if (b.quiet && name) return 0;
      return b.name === NAME_BLOCK && name && !short ? lettersPx(name.text) + LABEL_PAD_PX : labelPx(fieldName(b.name, t));
    },
  };
}

export const NameLetters = ({ text, width }: { text: string; width: number }) =>
  lettersPx(text) <= width && (
    <Box
      aria-hidden
      sx={{ display: "flex", width: "100%", fontFamily: fonts.mono, fontSize: LABEL_PX, lineHeight: 1 }}
    >
      {[...text].map((letter, i) => (
        <Box key={i} component="span" sx={{ flex: "1 1 0", minWidth: 0, textAlign: "center" }}>
          {letter}
        </Box>
      ))}
    </Box>
  );

interface FieldBlocksProps {
  layout: PreviewField[];
  scale: ByteScale;
  width: number;
  name?: NameBytes;
  fake?: boolean;
}

export const FieldBlocks = ({ layout, scale, width, name, fake = false }: FieldBlocksProps) => {
  const { t } = useTranslation();
  const tones = fake
    ? [alpha(facets.fake, 0.14), alpha(facets.fake, 0.28)]
    : [colors.accent.tertiary, colors.accent.primaryStrong];
  return mapBlocks(layout, name && [name.start, name.start + name.text.length]).map((b, i) => {
    const left = scale.at(b.start);
    const share = scale.at(b.end) - left;
    const label = fieldName(b.name, t);
    const isName = b.name === NAME_BLOCK;
    const letters = isName && name && lettersPx(name.text) <= share * width ? name.text : undefined;
    const fits = !letters && !b.quiet && labelPx(label) <= share * width + 0.5;
    return (
      <Tooltip
        key={`${b.name}-${b.start}`}
        title={t("sets.packets.range", { name: label, from: b.start, to: b.end - 1 })}
      >
        <Box
          sx={{
            position: "absolute",
            top: 0,
            bottom: 0,
            left: `${left * 100}%`,
            width: `${share * 100}%`,
            bgcolor: isName ? colors.accent.secondary : tones[i % 2],
            borderRight: isName ? undefined : `1px solid ${colors.border.light}`,
            overflow: "hidden",
            whiteSpace: "nowrap",
            px: fits ? 0.5 : 0,
            display: "flex",
            alignItems: "center",
            fontFamily: fonts.mono,
            fontSize: LABEL_PX,
            color: isName ? colors.secondary : colors.text.secondary,
          }}
        >
          {letters ? <NameLetters text={letters} width={share * width} /> : fits && label}
        </Box>
      </Tooltip>
    );
  });
};
