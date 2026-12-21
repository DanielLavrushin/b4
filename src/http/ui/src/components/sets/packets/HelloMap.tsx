import { useEffect } from "react";
import { Box, ButtonBase, Typography } from "@mui/material";
import { alpha } from "@mui/material/styles";
import { useTranslation } from "react-i18next";
import { colors, fonts } from "@design";
import type { PreviewField } from "@models/setPreview";
import { measureText, useElementWidth } from "@common/charts/measure";
import { FieldBlocks } from "./FieldBlocks";
import { PACKET_ROW_SX } from "./PacketRows";
import type { ByteScale, NameBytes } from "./previewModel";

const CUT_LABEL_PX = 10;
const CUT_LABEL_GAP_PX = 4;
const CUT_HIT_PX = 12;
const NAME_SX = { minWidth: 0, gridArea: "name" } as const;

interface HelloMapProps {
  title: string;
  layout: PreviewField[];
  scale: ByteScale;
  sniStart: number;
  sniEnd: number;
  sni?: NameBytes;
  cuts: number[];
  onWidth?: (width: number) => void;
  onCut?: (el: HTMLElement) => void;
  cutsMarked?: boolean;
  onOpen?: (el: HTMLElement) => void;
  opened?: boolean;
}

export const HelloMap = ({
  title,
  layout,
  scale,
  sniStart,
  sniEnd,
  sni,
  cuts,
  onWidth,
  onCut,
  cutsMarked = false,
  onOpen,
  opened = false,
}: HelloMapProps) => {
  const { t } = useTranslation();
  const [ref, width] = useElementWidth<HTMLDivElement>();
  useEffect(() => onWidth?.(width), [width, onWidth]);
  const at = (n: number) => `${scale.at(n) * 100}%`;
  const labelled = new Set<number>();
  let lastEdge = -Infinity;
  for (const c of cuts) {
    const half = measureText(String(c), CUT_LABEL_PX) / 2;
    const x = scale.at(c) * width;
    if (x - half < lastEdge + CUT_LABEL_GAP_PX) continue;
    labelled.add(c);
    lastEdge = x + half;
  }

  const name = (
    <>
      <Typography variant="body2" sx={{ fontWeight: 600 }}>
        {title}
      </Typography>
      <Typography variant="caption" sx={{ color: colors.text.secondary, fontFamily: fonts.mono }}>
        {t("sets.packets.badge.bytes", { count: scale.total })}
        {sniEnd > sniStart && ` · SNI ${sniStart}-${sniEnd - 1}`}
      </Typography>
    </>
  );

  return (
    <Box sx={PACKET_ROW_SX}>
      <Box sx={{ gridArea: "time" }} />
      {onOpen ? (
        <ButtonBase
          component="div"
          onClick={(e) => onOpen(e.currentTarget)}
          aria-current={opened || undefined}
          sx={{
            ...NAME_SX,
            display: "block",
            textAlign: "left",
            mx: -0.5,
            px: 0.5,
            borderRadius: 1,
            bgcolor: opened ? colors.accent.primary : undefined,
            "&:hover, &.Mui-focusVisible": {
              bgcolor: opened ? colors.accent.primaryHover : colors.accent.primaryStrong,
            },
          }}
        >
          {name}
        </ButtonBase>
      ) : (
        <Box sx={NAME_SX}>{name}</Box>
      )}
      <Box ref={ref} sx={{ position: "relative", height: 44, gridArea: "track" }}>
        <Box
          sx={{
            position: "absolute",
            inset: "0 0 14px 0",
            border: `1px solid ${colors.border.default}`,
            borderRadius: 0.5,
            overflow: "hidden",
            bgcolor: colors.background.dark,
          }}
        >
          <FieldBlocks layout={layout} scale={scale} width={width} name={sni} />
          <Box
            sx={{
              position: "absolute",
              bottom: 0,
              height: 3,
              left: at(sniStart),
              width: `${(scale.at(sniEnd) - scale.at(sniStart)) * 100}%`,
              bgcolor: colors.secondary,
            }}
          />
        </Box>
        {cuts.map((c, i) => {
          const sx = { position: "absolute", left: at(c), top: 0, bottom: 0, width: CUT_HIT_PX, ml: `-${CUT_HIT_PX / 2}px` } as const;
          const mark = (
            <>
              <Box sx={{ position: "absolute", left: "50%", top: -2, bottom: 12, width: 2, ml: "-1px", bgcolor: colors.primaryLight }} />
              {labelled.has(c) && (
                <Typography
                  component="span"
                  sx={{
                    position: "absolute",
                    left: "50%",
                    bottom: 0,
                    transform: "translateX(-50%)",
                    fontFamily: fonts.mono,
                    fontSize: CUT_LABEL_PX,
                    lineHeight: 1,
                    color: alpha(colors.text.primary, 0.8),
                  }}
                >
                  {c}
                </Typography>
              )}
            </>
          );
          return onCut ? (
            <ButtonBase
              key={i}
              onClick={(e) => onCut(e.currentTarget)}
              aria-label={t("sets.packets.panel.cutAt", { n: c })}
              aria-current={cutsMarked || undefined}
              sx={{
                ...sx,
                borderRadius: 0.5,
                ...(cutsMarked && {
                  bgcolor: colors.accent.primary,
                  outline: `1px solid ${colors.primaryLight}`,
                  outlineOffset: -1,
                }),
                "&:hover, &.Mui-focusVisible": { bgcolor: colors.accent.primaryHover },
              }}
            >
              {mark}
            </ButtonBase>
          ) : (
            <Box key={i} sx={sx}>
              {mark}
            </Box>
          );
        })}
      </Box>
    </Box>
  );
};
